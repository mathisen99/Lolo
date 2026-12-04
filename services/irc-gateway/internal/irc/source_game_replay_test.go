package irc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
)

// The provider is scripted; tool discovery, validation, the worker, gateway,
// database, receipt reuse and the two IRC participants are real fixture paths.
func TestSourceAndGameReceiptBinaryReplay(t *testing.T) {
	source := os.Getenv("LOLO_REPLAY_WORKER_SOURCE")
	if source == "" {
		t.Skip("requires local worker source for binary replay")
	}
	const room = "#fixture"
	const link = "https://botbin.net/site/aa1234567890"
	const gameDir = "services/ai-worker/internal/features/games"
	var turn, round atomic.Int32
	var replayGameRequest atomic.Value
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []struct{ Type, Output string }
			Text  struct{ Format struct{ Name string } }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		msg := func(v any) any {
			b, _ := json.Marshal(v)
			return map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": string(b)}}}
		}
		call := func(d toolspec.Definition, args map[string]string) any {
			b, _ := json.Marshal(tradeFields(d, args))
			return map[string]string{"type": "function_call", "name": d.Name, "call_id": "action-" + d.Name + "-" + string(rune('a'+round.Load())), "arguments": string(b)}
		}
		final := func(answer string) any {
			return msg(map[string]any{"answer": answer, "summary": answer, "python_verified": false, "math_evidence": []string{}, "source_urls": []string{}, "show_sources": false})
		}
		var last string
		for _, item := range req.Input {
			if item.Type == "function_call_output" {
				last = item.Output
			}
		}
		expect := func(want string) {
			t.Helper()
			if !strings.Contains(last, want) {
				t.Errorf("turn %d round %d missing %q in result %s", turn.Load(), round.Load(), want, last)
			}
		}
		var out any
		if req.Text.Format.Name == "action_scope" {
			out = msg(map[string]string{"reason": "within_scope"})
		} else if round.Add(1) == 1 {
			out = msg(map[string]any{"invited_responder": "Lolo", "choices": nil, "basis": "Addressed question", "recipient": map[string]string{"kind": "asker"}})
		} else {
			switch turn.Load() {
			case 0:
				switch round.Load() {
				case 2:
					out = call(toolspec.Source, map[string]string{"action": "read", "path": gameDir + "/bundle.go", "start": "0"})
				case 3:
					expect("one-based")
					out = call(toolspec.Source, map[string]string{"action": "list", "path": gameDir})
				default:
					expect(gameDir + "/bundle.go")
					out = final("Found the game bundler.")
				}
			case 1:
				if round.Load() == 2 {
					out = call(toolspec.GameWithImages, map[string]string{"brief": "A small shared-screen tile puzzle using DOM buttons", "soundtrack": "scrimshaw"})
				} else {
					expect(`"stage":"queued"`)
					out = final("Game queued as #1.")
				}
			case 2:
				if round.Load() == 2 {
					out = call(toolspec.TaskActivity, map[string]string{"view": "inspect", "scope": "channel", "reference": replayGameRequest.Load().(string)})
				} else {
					expect(link)
					expect(`"create_game":1`)
					out = final("Here is the game: " + link)
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{out}, "usage": map[string]int{"input_tokens": 60, "output_tokens": 30}})
	}))
	defer api.Close()
	buildFixtureWorker(t, source, api.URL, "")
	withLiveAgentEnv(t, []string{"OPENAI_API_KEY=fixture", "BOTBIN_TOKEN=fixture", "BROWSERBASE_API_KEY=", "HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost,::1"}, func(s *session, ask liveMention) {
		if _, err := s.g.DB.Exec("DELETE FROM tool_policy WHERE network=? AND rule=?", s.g.DB.Network, toolspec.Source.Name); err != nil {
			t.Fatal(err)
		}
		s.g.Config.GameJobs = true
		reply, _ := ask("Tester", room, "Lolo, find the source of your game bundler.")
		if !strings.Contains(reply, "found the game bundler") {
			t.Fatal(reply)
		}
		round.Store(0)
		turn.Store(1)
		reply, _ = ask("Tester", room, "Lolo, build a small shared-screen tile puzzle using DOM buttons.")
		if !strings.Contains(reply, "#1") {
			t.Fatal(reply)
		}
		job, err := s.g.DB.GameStatus(t.Context(), 1, room, "tester!u@fixture")
		if err != nil {
			t.Fatal(err)
		}
		if err = s.g.DB.FinishGame(t.Context(), v1.GameUpdate{ID: job.ID, Stage: "done", URL: link, ExpiresAt: time.Now().Add(time.Hour)}, time.Now()); err != nil {
			t.Fatal(err)
		}
		var id string
		if err = s.g.DB.QueryRow("SELECT request_id FROM events WHERE public_tool='create_game' AND name='ai.tool_start' ORDER BY id DESC LIMIT 1").Scan(&id); err != nil {
			t.Fatal(err)
		}
		replayGameRequest.Store(id)
		if err = s.g.DB.GameNotified(1); err != nil {
			t.Fatal(err)
		}
		round.Store(0)
		turn.Store(2)
		reply, _ = ask("NewRelay", room, "Lolo, can I get the playable link from the earlier puzzle build?")
		if !strings.Contains(reply, link) {
			t.Fatal(reply)
		}
	})
}
