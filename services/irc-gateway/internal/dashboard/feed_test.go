package dashboard

import (
	"encoding/json"
	"fmt"
	"lolo.local/irc-gateway/internal/state"
	"net/url"
	"testing"
	"time"
)

func TestMergedNetworkHistory(t *testing.T) {
	v := &Viewer{Dir: t.TempDir(), Rizon: &Viewer{Dir: t.TempDir()}}
	defer v.Close()
	defer v.Rizon.Close()
	now := time.Now().Add(-time.Hour)
	for index, src := range []*Viewer{v, v.Rizon} {
		db, err := state.Open(src.Dir, "fixture", "run", "#test-room")
		if err != nil {
			t.Fatal(err)
		}
		for i := range 125 {
			id := put(t, db.DB, now.Add(time.Duration(2*i+index)*time.Second), "ask", "")
			if _, err := db.Exec("UPDATE events SET component='ai',request_id=? WHERE id=?", fmt.Sprint(i), id); err != nil {
				t.Fatal(err)
			}
		}
		db.Close()
	}
	for _, kind := range []string{"requests", "events"} {
		seen := map[string]bool{}
		var before string
		var last int64
		for n := 0; n < 12; n++ {
			w := request(v, "/api/feed/"+kind+"?before="+url.QueryEscape(before))
			var page struct {
				Events []networkEvent
				Cursor map[string]int64
				Before string
			}
			if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || w.Code != 200 {
				t.Fatalf("page %d: %v", w.Code, err)
			}
			for _, e := range page.Events {
				k := fmt.Sprintf("%s/%d", e.Network, e.ID)
				if seen[k] || last != 0 && e.Time > last {
					t.Fatalf("%s duplicated or unordered %s", kind, k)
				}
				seen[k] = true
				last = e.Time
			}
			before = page.Before
			if before == "" {
				break
			}
		}
		if len(seen) != 250 {
			t.Fatalf("%s retained %d", kind, len(seen))
		}
	}
	if w := request(v, "/api/feed/events?before=wrong"); w.Code != 400 {
		t.Fatal(w.Code)
	}
	w := request(v, "/api/feed/requests?network=Rizon&request=3")
	var page struct{ Events []networkEvent }
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || len(page.Events) != 1 || page.Events[0].Network != "Rizon" {
		t.Fatal("scoped detail")
	}
}
