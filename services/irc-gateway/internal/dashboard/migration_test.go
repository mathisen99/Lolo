package dashboard

import (
	"encoding/json"
	"lolo.local/irc-gateway/internal/state"
	"testing"
	"time"
)

func TestHistoryAcrossActivityMigration(t *testing.T) {
	dir := t.TempDir()
	s, err := state.Open(dir, "network", "run", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	first := put(t, s.DB, time.Now(), "before upgrade", "")
	if _, err = s.Exec("DROP INDEX IF EXISTS events_request_id; ALTER TABLE events DROP COLUMN actor; ALTER TABLE events DROP COLUMN request_id; PRAGMA user_version=1"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	v := &Viewer{Dir: dir}
	defer v.Close()
	history := func(q string) []state.Event {
		t.Helper()
		r := request(v, "/api/events?"+q)
		var p struct{ Events []state.Event }
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &p) != nil {
			t.Fatal(r.Code, r.Body)
		}
		return p.Events
	}
	if events := history("q=upgrade"); len(events) != 1 || events[0].ID != first {
		t.Fatal(events)
	}
	s, err = state.Open(dir, "network", "run", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	id := put(t, s.DB, time.Now(), "Asked Lolo", "test question")
	if _, err = s.Exec("UPDATE events SET actor='Mira',request_id='test-request',component='ai' WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"q=Mira", "component=ai&q=test-request", "q=test+question"} {
		if events := history(q); len(events) != 1 || events[0].Actor != "Mira" || events[0].RequestID != "test-request" || events[0].Body != "test question" {
			t.Fatal(q, events)
		}
	}
	if _, err = s.Exec("UPDATE events SET ts=? WHERE id=?", time.Now().Add(-25*time.Hour).UnixMilli(), id); err != nil {
		t.Fatal(err)
	}
	if events := history("q=test+question"); len(events) != 0 {
		t.Fatal("expired question was searchable")
	}
	if events := history("q=Mira"); len(events) != 1 || events[0].Body != "" {
		t.Fatal(events)
	}
}
