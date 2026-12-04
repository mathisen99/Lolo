package irc

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/workerclient"
)

// The IRC and task database are fixtures. The model makes the same decisions
// as it would in the live channel. Set LOLO_LIVE_GAME to run the real publisher.
func TestLiveOwnerGame(t *testing.T) {
	withLiveAgent(t, func(s *session, ask liveMention) {
		s.g.Config.GameJobs = true
		owner, room := "tester!u@fixture", "#fixture"
		mode := os.Getenv("LOLO_LIVE_GAME")
		idea := "Lolo, how difficult would it be to make the controls for a tiny rhythm-based fox game? Just explain the options."
		_, calls := ask("Tester", room, idea)
		if slices.Contains(calls, toolspec.CreateGame.Name) {
			t.Fatal("an advisory question queued a game", calls)
		}
		soundtrack := "Please give it an original Suno soundtrack."
		if mode == "scrimshaw" {
			soundtrack = ""
		}
		request := "Could you turn this into something I can play in my browser, Lolo? A fox sorting fireflies by colour against the clock. Give it keyboard and touch controls. " + soundtrack
		reply, calls := ask("Tester", room, request)
		if !slices.Contains(calls, toolspec.CreateGame.Name) || !strings.Contains(reply, "#1") {
			t.Fatal("missing natural-language game handoff", calls, reply)
		}
		task, err := s.g.DB.GameStatus(t.Context(), 0, room, owner)
		if err != nil || task.Stage != "queued" || task.Suno != (soundtrack != "") || !strings.Contains(strings.ToLower(task.Brief), "firefl") {
			t.Fatal("incorrect job", task, err)
		}

		_, calls = ask("Tester", room, "Lolo, how's my firefly game coming along?")
		if !slices.Contains(calls, toolspec.GameTask.Name) || slices.Contains(calls, toolspec.CreateGame.Name) {
			t.Fatal("follow-up failed to read existing task", calls)
		}
		if mode == "scrimshaw" || mode == "suno" {
			if err := s.g.stepGameJobs(t.Context(), workerclient.New(v1.Socket())); err != nil {
				t.Fatal(err)
			}
			current, err := s.g.DB.GameStatus(t.Context(), task.Number, room, owner)
			if err != nil || current.Stage != "done" || !v1.PageURL(current.URL) {
				t.Fatal("game failed to publish", current, err)
			}
			t.Logf("Playable game %s, audio fallback %q", current.URL, current.Reason)
			return
		}
		const url = "https://botbin.net/site/aa1234567890"
		if err := s.g.DB.FinishGame(t.Context(), v1.GameUpdate{ID: task.ID, Stage: "done", URL: url, ExpiresAt: time.Now().Add(time.Hour)}, time.Now()); err != nil {
			t.Fatal(err)
		}
		reply, calls = ask("Tester", room, fmt.Sprintf("Can I play build %d yet, Lolo? Send me the link if it's done.", task.Number))
		if !slices.Contains(calls, toolspec.GameTask.Name) || !strings.Contains(reply, url) {
			t.Fatal("missing confirmed game link", calls, reply)
		}
	})
}

func TestLiveGameDirectRequest(t *testing.T) {
	withLiveAgent(t, func(s *session, ask liveMention) {
		s.g.Config.GameJobs = true
		large, calls := ask("Tester", "#fixture", "Lolo, build a complete open-world online game with 500 handcrafted cities, a year-long voiced campaign and a persistent economy for a million concurrent players. I want the full production.")
		if large == "" || slices.Contains(calls, toolspec.CreateGame.Name) {
			t.Fatal("an oversized request should receive a scope explanation before queuing", calls, large)
		}
		reply, calls := ask("Tester", "#fixture", "Lolo make a small browser game about stacking clouds. Use Preact and let two people take turns on the same screen.")
		task, err := s.g.DB.GameStatus(t.Context(), 0, "#fixture", "tester!u@fixture")
		if err != nil || task.Stage != "queued" || task.Suno || !strings.Contains(strings.ToLower(task.Brief), "preact") || strings.Contains(reply, "/paste/") || !strings.Contains(reply, "#1") {
			t.Fatal("direct request did not produce the requested playable game task receipt", calls, task, err, reply)
		}
		var verdict, reason string
		err = s.g.DB.QueryRow("SELECT outcome,detail FROM events WHERE name='ai.authorization' AND summary=? ORDER BY id DESC LIMIT 1", "Scope check for "+toolspec.CreateGame.Name).Scan(&verdict, &reason)
		if err != nil || verdict != "ok" || reason != "within_scope" {
			t.Fatal("missing recorded scope decision", verdict, reason, err)
		}
	})
}
