package irc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
)

func TestSocialWatchBinaryChannelReplay(t *testing.T) {
	source := os.Getenv("LOLO_REPLAY_NEWS_WORKER_SOURCE")
	if source == "" {
		t.Skip("requires local worker source for isolated binary replay")
	}
	const askText = "Lolo, monitor fixture on X and notify us whenever they post info about resets."
	var rounds atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input json.RawMessage
			Tools []struct {
				Name       string
				Parameters json.RawMessage
			}
		}
		if r.URL.Path != "/responses" || json.NewDecoder(r.Body).Decode(&req) != nil {
			t.Error("unexpected model request")
			w.WriteHeader(400)
			return
		}
		msg := func(fields map[string]any) any {
			b, _ := json.Marshal(fields)
			return map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": string(b)}}}
		}
		var output any
		switch rounds.Add(1) {
		case 1:
			output = msg(map[string]any{"invited_responder": "Lolo", "choices": nil, "basis": "Addressed mention", "recipient": map[string]string{"kind": "asker"}})
		case 2:
			found := false
			for _, tool := range req.Tools {
				if tool.Name == toolspec.FeedWatches.Name && strings.Contains(string(tool.Parameters), "x:HANDLE") {
					found = true
				}
			}
			if !found || !strings.Contains(strings.ToLower(string(req.Input)), "resets") {
				t.Error("social capability or mention missing")
			}
			args := feedArgs("create", "")
			args["source"] = "x:fixture"
			args["topic"] = "news about resets"
			args["terms"] = "reset, resets, starts over"
			args["order"] = "feed"
			b, _ := json.Marshal(args)
			output = map[string]string{"type": "function_call", "name": toolspec.FeedWatches.Name, "call_id": "watch", "arguments": string(b)}
		case 3:
			if !strings.Contains(string(req.Input), "proposed_tool") {
				t.Error("missing action scope check")
			}
			output = msg(map[string]any{"reason": "within_scope"})
		case 4:
			if !strings.Contains(string(req.Input), "x:id:123") || !strings.Contains(string(req.Input), "#fixture") {
				t.Error("model did not receive saved watch")
			}
			output = msg(map[string]any{"answer": "Watch 1 is active for reset updates.", "summary": "Saved.", "source_urls": []string{}, "show_sources": false})
		default:
			t.Error("unexpected round")
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{output}, "usage": map[string]int{"input_tokens": 60, "output_tokens": 25}})
	}))
	defer api.Close()
	buildFixtureWorker(t, source, api.URL, "")
	withLiveAgentEnv(t, []string{"OPENAI_API_KEY=fixture", "BOTBIN_TOKEN=fixture", "HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost,::1"}, func(s *session, ask liveMention) {
		s.g.Worker = &scriptedFeed{Worker: s.g.Worker, lists: map[string]v1.FeedSnapshot{"x:fixture": {AccountSource: "x:id:123", Name: "X @fixture"}}}
		out, _ := ask("Tester", "#fixture", askText)
		w, err := s.g.DB.FeedWatches(t.Context(), "x:id:123", 0)
		if rounds.Load() != 4 || !strings.Contains(out, "watch 1") || err != nil || len(w) != 1 || w[0].Room != "#fixture" || w[0].Topic != "news about resets" {
			t.Fatal(out, w, err, rounds.Load())
		}
	})
}
