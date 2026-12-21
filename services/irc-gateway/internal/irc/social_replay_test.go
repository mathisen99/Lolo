package irc

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"lolo.local/contracts/toolspec"
	"lolo.local/irc-gateway/internal/feedwatch"
	"lolo.local/irc-gateway/internal/state"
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
		case 5:
			output = msg(map[string]any{"invited_responder": "Lolo", "choices": nil, "basis": "Direct follow-up", "recipient": map[string]string{"kind": "asker"}})
		case 6:
			args, _ := json.Marshal(map[string]string{"scope": "channel", "speaker": "Lolo", "keywords": "reset landed", "view": "newest", "from": "", "through": "", "zone": "", "offset": ""})
			output = map[string]string{"type": "function_call", "name": toolspec.History.Name, "call_id": "find", "arguments": string(args)}
		case 7:
			const link = "https://x.com/fixture/status/99"
			if !strings.Contains(string(req.Input), "X @fixture · Reset landed. | "+link) {
				t.Error("missing delivered alert in history results")
			}
			output = msg(map[string]any{"answer": "Reset landed. " + link, "summary": "Reset landed.", "source_urls": []string{link}, "show_sources": true})
		default:
			t.Error("unexpected round")
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{output}, "usage": map[string]int{"input_tokens": 60, "output_tokens": 25}})
	}))
	defer api.Close()
	// Use the worker's real account reader. On subsequent polls the profile
	// endpoint fails but the pinned timeline has a verified public author.
	var timelines atomic.Int32
	fx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/2/profile/fixture":
			fmt.Fprint(w, `{"code":200,"user":{"id":"123","screen_name":"fixture","protected":false}}`)
		case "/2/profile/id:123":
			http.NotFound(w, r)
		case "/2/profile/id:123/statuses":
			if timelines.Add(1) == 1 {
				fmt.Fprint(w, `{"code":200,"results":[]}`)
				return
			}
			fmt.Fprintf(w, `{"code":200,"results":[{"type":"status","id":"99","text":"Reset landed.","created_timestamp":%d,"author":{"id":"123","screen_name":"fixture","protected":false}}]}`, time.Now().Unix())
		default:
			t.Error("unexpected provider path", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer fx.Close()
	buildFixtureWorker(t, source, api.URL, "", fixtureReplacement{"internal/features/socialfeed/x.go", "https://api.fxtwitter.com/2/profile/", fx.URL + "/2/profile/"})
	withLiveAgentEnv(t, []string{"OPENAI_API_KEY=fixture", "BOTBIN_TOKEN=fixture", "HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost,::1"}, func(s *session, ask liveMention) {
		out, _ := ask("Tester", "#fixture", askText)
		w, err := s.g.DB.FeedWatches(t.Context(), "x:id:123", 0)
		if rounds.Load() != 4 || !strings.Contains(out, "watch 1") || err != nil || len(w) != 1 || w[0].Room != "#fixture" || w[0].Topic != "news about resets" {
			t.Fatal(out, w, err, rounds.Load())
		}
		poller := feedwatch.Poller{DB: s.g.DB, Worker: s.g.Worker.(feedwatch.Worker)}
		now := time.Now()
		for i := range 2 {
			if err := poller.Poll(t.Context(), now.Add(time.Duration(i)*6*time.Minute)); err != nil {
				t.Fatal(err)
			}
			if err := s.deliverFeed(t.Context()); err != nil {
				t.Fatal(err)
			}
			select {
			case packet := <-s.w.aiOut:
				if i != 0 || packet.line != "PRIVMSG #fixture :\x02X @fixture\x02 · Reset landed. | https://x.com/fixture/status/99" {
					t.Fatal("wrong or duplicate alert", packet.line)
				}
				if ok, err := packet.before(); !ok || err != nil {
					t.Fatal(ok, err)
				}
				if err := packet.written(); err != nil {
					t.Fatal(err)
				}
			default:
				if i == 0 {
					t.Fatal("missing alert during profile failure")
				}
			}
		}
		result := modelChoice(t, s, "#fixture", "tester!u@fixture", toolspec.TaskActivity.Name, map[string]string{"view": "inspect", "scope": "self", "query": "", "reference": "", "offset": ""})
		activity, ok := result.Data.(state.TaskActivity)
		if !ok || activity.Tools[toolspec.FeedWatches.Name] != 1 || timelines.Load() != 3 || rounds.Load() != 4 {
			t.Fatal("unexpected watch activity", result, timelines.Load(), rounds.Load())
		}
		out, _ = ask("Tester", "#fixture", "Lolo, find your reset alert in this channel's history and give me its link.")
		if !strings.Contains(out, "https://x.com/fixture/status/99") || rounds.Load() != 7 {
			t.Fatal("missing alert link", out, rounds.Load())
		}
		result = modelChoice(t, s, "#fixture", "tester!u@fixture", toolspec.TaskActivity.Name, map[string]string{"view": "inspect", "scope": "self", "query": "", "reference": "", "offset": ""})
		activity, ok = result.Data.(state.TaskActivity)
		if !ok || activity.Tools[toolspec.History.Name] != 1 || activity.ToolStarts != 1 || activity.ProviderCalls != 3 {
			t.Fatal("unexpected history activity", result)
		}
	})
}
