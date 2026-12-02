package dashboard

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func TestGamesFeedFollowsEachNetworkAndResumesFromSnapshot(t *testing.T) {
	v := &Viewer{Dir: t.TempDir(), Rizon: &Viewer{Dir: t.TempDir()}}
	defer v.Close()
	defer v.Rizon.Close()
	now := time.Now()
	var db *state.Store
	var task state.GameTask
	for _, viewer := range []*Viewer{v, v.Rizon} {
		var err error
		db, err = state.Open(viewer.Dir, "fixture", "run", "#test-room")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec("INSERT INTO users(network,mask,role) VALUES(?,?,'owner')", db.Network, "mira!i@h"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.QueueGame(t.Context(), "#games", "mira!i@h", "Mira", "fixture", "Build an orchard game", false, now); err != nil {
			t.Fatal(err)
		}
		task, err = db.ClaimGame(t.Context(), now)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.GameStage(t.Context(), task.ID, "building", now); err != nil {
			t.Fatal(err)
		}
		if err := db.RecordGameActivity(task, now.Add(-25*time.Hour), "Codex update", "expired commentary"); err != nil {
			t.Fatal(err)
		}
	}
	w := request(v, "/api/feed/games?q=%231")
	var page struct {
		Events []networkEvent
		Cursor map[string]int64
	}
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || len(page.Events) != 6 {
		t.Fatalf("snapshot: %d events, %v", len(page.Events), err)
	}
	if strings.Contains(w.Body.String(), "expired commentary") {
		t.Fatal("snapshot contained expired commentary")
	}
	counts := map[string]int{}
	for _, event := range page.Events {
		if event.RequestID != "game-1" {
			t.Fatal(event)
		}
		counts[event.Network]++
	}
	if counts["Rizon"] != 3 || counts["Libera"] != 3 {
		t.Fatal(counts)
	}
	other := task
	other.Number = 10
	if err := db.RecordGameActivity(other, now, "Codex update", "another task"); err != nil {
		t.Fatal(err)
	}
	exact := request(v, "/api/feed/games?network=Rizon&request=game-1")
	var focused struct {
		Events []networkEvent
		Cursor map[string]int64
	}
	if err := json.Unmarshal(exact.Body.Bytes(), &focused); err != nil || len(focused.Events) != 3 {
		t.Fatalf("focused snapshot: %s (%v)", exact.Body.String(), err)
	}
	for _, e := range focused.Events {
		if e.Network != "Rizon" || e.RequestID != "game-1" {
			t.Fatal(e)
		}
	}
	server := httptest.NewServer(v.Handler())
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	url := fmt.Sprintf("%s/api/networks/Rizon/stream?component=games&request=game-1&after=%d", server.URL, focused.Cursor["Rizon"])
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if err := db.RecordGameActivity(other, time.Now(), "Codex update", "wrong live task"); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordGameActivity(task, time.Now(), "Codex update", "Working on touch controls."); err != nil {
		t.Fatal(err)
	}
	stream := bufio.NewScanner(response.Body)
	eventType := ""
	for stream.Scan() {
		if stream.Text() == "" {
			eventType = ""
			continue
		}
		if name, ok := strings.CutPrefix(stream.Text(), "event: "); ok {
			eventType = name
			continue
		}
		if eventType == "cursor" {
			continue
		}
		if data, ok := strings.CutPrefix(stream.Text(), "data: "); ok {
			var activity state.Event
			if err := json.Unmarshal([]byte(data), &activity); err != nil ||
				activity.Name != "game.codex" || activity.Body != "Working on touch controls." {
				t.Fatalf("unexpected resumed event %q: %v", data, err)
			}
			return
		}
	}
	t.Fatalf("no activity in live stream: %v", stream.Err())
}

func TestStoredGameFailureHasCurrentReaderDescription(t *testing.T) {
	s, err := state.Open(t.TempDir(), "fixture", "run", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	j := state.StartJournal(s, io.Discard)
	for _, code := range []string{v1.GameReasonAuthorTimeout, v1.GameReasonBuildTimeout, "not_permitted", "validation"} {
		j.Emit(state.Event{Time: time.Now().UnixMilli(), Component: "games", Name: "game.failed", Outcome: code, Summary: "Game build failed"})
	}
	j.Close()
	rows, err := events(s.DB, nil, 0, 0, 100, true)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, e := range rows {
		if e.Name == "game.failed" {
			found++
			if e.Detail != v1.GameFailureText(e.Outcome) || e.Detail == v1.GameFailureText("") {
				t.Fatal(e)
			}
		}
	}
	if found != 4 {
		t.Fatal(found)
	}
}
