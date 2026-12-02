package dashboard

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"lolo.local/irc-gateway/internal/state"
)

func request(v *Viewer, target string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "http://localhost"+target, nil)
	w := httptest.NewRecorder()
	v.Handler().ServeHTTP(w, r)
	return w
}
func put(t *testing.T, db *sql.DB, ts time.Time, summary, body string) int64 {
	t.Helper()
	r, err := db.Exec("INSERT INTO events(ts,level,component,name,summary,run,connection,direction,numeric,channel,detail,body) VALUES(?,'INFO','irc','test',?,'run','abc','in','001','#test-room','',?)", ts.UnixMilli(), summary, body)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	return id
}

type pipeResponse struct {
	h http.Header
	w *io.PipeWriter
}

func (p pipeResponse) Header() http.Header         { return p.h }
func (p pipeResponse) WriteHeader(int)             {}
func (p pipeResponse) Write(b []byte) (int, error) { return p.w.Write(b) }
func (p pipeResponse) Flush()                      {}
func TestViewerBeforeStartHistoryAndResume(t *testing.T) {
	dir := t.TempDir()
	v := &Viewer{Dir: dir}
	defer v.Close()
	if got := request(v, "/api/status"); got.Code != 200 || !strings.Contains(got.Body.String(), "awaiting first run") {
		t.Fatal(got)
	}
	if got := request(v, "/api/events"); !strings.Contains(got.Body.String(), `"events":[]`) {
		t.Fatal(got.Body)
	}
	s, err := state.Open(dir, "libera", "run", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.BeginRun(); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	first := put(t, s.DB, now.Add(-25*time.Hour), "first", "expired-text")
	second := put(t, s.DB, now, "second", "current-text")
	for _, q := range []string{"?q=expired-text", "?level=ERROR", "?channel=%23else", "?connection=no", "?numeric=002"} {
		if got := request(v, "/api/events"+q); !strings.Contains(got.Body.String(), `"events":[]`) {
			t.Fatal(got.Body)
		}
	}
	h := request(v, "/api/events?q="+url.QueryEscape("current-text"))
	var page struct {
		Events []state.Event
		Cursor int64
	}
	if err = json.Unmarshal(h.Body.Bytes(), &page); err != nil || len(page.Events) != 1 || page.Cursor != second {
		t.Fatal(err, page)
	}
	r := httptest.NewRequest("GET", "http://localhost/api/stream?after=0", nil)
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	r.Header.Set("Last-Event-ID", "1")
	reader, writer := io.Pipe()
	defer reader.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer writer.Close()
		v.Handler().ServeHTTP(pipeResponse{make(http.Header), writer}, r)
	}()
	scan := bufio.NewScanner(reader)
	var event state.Event
	for scan.Scan() {
		line := scan.Text()
		if strings.HasPrefix(line, "data: ") {
			if err = json.Unmarshal([]byte(line[6:]), &event); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	cancel()
	reader.Close()
	<-done
	if event.ID != second || event.ID == first {
		t.Fatal(event)
	}
	if err = s.Phase("stopped"); err != nil {
		t.Fatal(err)
	}
	if got := request(v, "/api/status"); !strings.Contains(got.Body.String(), "stopped") {
		t.Fatal(got.Body)
	}
	bad := httptest.NewRequest("GET", "http://attacker.invalid/api/events", nil)
	w := httptest.NewRecorder()
	v.Handler().ServeHTTP(w, bad)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
}
