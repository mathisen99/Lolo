package dashboard

import (
	"encoding/json"
	"lolo.local/irc-gateway/internal/state"
	"testing"
	"time"
)

func TestRequestsHydrateFullTimelineAndExpireText(t *testing.T) {
	dir := t.TempDir()
	s, err := state.Open(dir, "net", "run", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	v := &Viewer{Dir: dir}
	defer v.Close()
	putEvent := func(id, level, body string, at time.Time) {
		t.Helper()
		_, err := s.Exec(`INSERT INTO events(ts,level,component,name,summary,run,connection,direction,numeric,channel,detail,body,actor,request_id) VALUES(?,?,'ai','ai.tool_result','test','run','','','','#room','',?,'Mira',?)`, at.UnixMilli(), level, body, id)
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	putEvent("long", "INFO", "expired body", now.Add(-25*time.Hour))
	for range 205 {
		putEvent("long", "DEBUG", "tool", now)
	}
	putEvent("other", "INFO", "question", now)
	putEvent("long", "WARN", "matched", now)
	for _, query := range []string{"?level=WARN", "?q=matched", "?request=long"} {
		w := request(v, "/api/requests"+query)
		var page struct {
			Events []state.Event
			Cursor int64
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Events) != 207 || page.Events[0].Body != "" || page.Events[206].Body != "matched" {
			t.Fatal(query, w.Code, len(page.Events))
		}
	}
	w := request(v, "/api/requests?q=expired+body")
	var page struct{ Events []state.Event }
	if json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Events) != 0 {
		t.Fatal("expired text matched")
	}
}
