package irc

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"lolo.local/contracts/toolspec"
	"lolo.local/irc-gateway/internal/state"
)

// Replay an original song request through the real worker, Suno MCP client,
// gateway receipts and IRC delivery. Only the providers and MP3 host are fixtures.
func TestSongRetryBinaryChannelReplay(t *testing.T) {
	source := os.Getenv("LOLO_REPLAY_SONG_WORKER_SOURCE")
	if source == "" {
		t.Skip("requires local worker source for isolated binary replay")
	}
	const failedTake = "c21d9153-5dfb-4170-aa25-4bf7bd5875cb"
	const finishedTake = "bc039d28-3ad3-4250-9c85-6cf54a2aa99d"
	const link = "https://suno.com/song/" + finishedTake
	var creates atomic.Int32
	var firstKey atomic.Value
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage
			Method string
			Params struct {
				Name, ProtocolVersion string
				Arguments             map[string]any
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		if len(req.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch req.Method {
		case "server/discover":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "Method not found"}})
			return
		case "initialize":
			result = map[string]any{"protocolVersion": req.Params.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "fixture", "version": "1"}}
		case "tools/call":
			var content any
			switch req.Params.Name {
			case "account-usage":
				content = map[string]any{"allowed_models": []string{"v6"}}
			case "audio-create":
				key, _ := req.Params.Arguments["idempotency_key"].(string)
				take := failedTake
				switch creates.Add(1) {
				case 1:
					firstKey.Store(key)
					if key == "" || req.Params.Arguments["lyrics"] != "At dawn we count the threads" {
						t.Error("missing original submission")
					}
				case 2:
					take = finishedTake
					if key != firstKey.Load().(string)+":retry" || req.Params.Arguments["lyrics"] != "Two clocks slip a tick apart" {
						t.Error("replacement reused the first key or brief")
					}
				default:
					t.Error("unexpected extra paid submission")
				}
				content = map[string]any{"clip_ids": []string{take}}
			case "audio-wait":
				ids, _ := req.Params.Arguments["ids"].([]any)
				if len(ids) != 1 || (ids[0] != failedTake && ids[0] != finishedTake) {
					t.Error("unexpected take IDs", ids)
					w.WriteHeader(400)
					return
				}
				take := ids[0].(string)
				status := "failed"
				if take == finishedTake {
					status = "complete"
				}
				content = map[string]any{"clips": []map[string]string{{"id": take, "status": status}}}
			default:
				t.Error("unexpected Suno tool", req.Params.Name)
			}
			result = map[string]any{"structuredContent": content, "content": []any{}}
		default:
			t.Error("unexpected MCP method", req.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	defer provider.Close()

	var round atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []struct{ Type, Output string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		var previous string
		for _, item := range req.Input {
			if item.Type == "function_call_output" {
				previous = item.Output
			}
		}
		message := func(data any) any {
			raw, _ := json.Marshal(data)
			return map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": string(raw)}}}
		}
		var output any
		switch n := round.Add(1); n {
		case 1, 5:
			output = message(map[string]any{"invited_responder": "Lolo", "choices": nil, "basis": "Direct request", "recipient": map[string]string{"kind": "asker"}})
		case 2, 3:
			lyrics := "At dawn we count the threads"
			if n == 3 {
				if !strings.Contains(previous, `"status":"suno_all_takes_failed"`) || !strings.Contains(previous, `"retry_available":true`) {
					t.Error("missing retry feedback", previous)
				}
				lyrics = "Two clocks slip a tick apart"
			}
			args, _ := json.Marshal(tradeFields(toolspec.Song, map[string]string{"style": "dub bass and hip hop drums", "lyrics": lyrics, "vocals": "sung"}))
			output = map[string]string{"type": "function_call", "call_id": fmt.Sprint("song", n), "name": "create_song", "arguments": string(args)}
		case 4:
			if !strings.Contains(previous, link) {
				t.Error("missing listening link", previous)
			}
			output = message(map[string]any{"answer": "The new vocal take is ready. " + link, "summary": "Ready.", "python_verified": false, "math_evidence": []string{}, "source_urls": []string{}, "show_sources": false})
		case 6:
			args := map[string]string{"view": "inspect", "scope": "self", "reference": "", "query": "", "offset": ""}
			raw, _ := json.Marshal(args)
			output = map[string]string{"type": "function_call", "call_id": "activity", "name": toolspec.TaskActivity.Name, "arguments": string(raw)}
		case 7:
			var activity struct{ Data state.TaskActivity }
			if err := json.Unmarshal([]byte(previous), &activity); err != nil || activity.Data.Tools[toolspec.Song.Name] != 2 {
				t.Error("missing two song tool starts", previous)
			}
			var outcomes []string
			for _, event := range activity.Data.Events {
				if event.Kind == "tool_result" && event.Tool == toolspec.Song.Name {
					outcomes = append(outcomes, event.Status)
				}
			}
			if !slices.Equal(outcomes, []string{"suno_all_takes_failed", "ok"}) || strings.Contains(previous, "Two clocks slip") {
				t.Error("incorrect public retry activity", previous)
			}
			output = message(map[string]any{"answer": "The second attempt succeeded.", "summary": "Two attempts.", "python_verified": false, "math_evidence": []string{}, "source_urls": []string{}, "show_sources": false})
		default:
			t.Error("unexpected model round")
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{output}, "usage": map[string]int{"input_tokens": 60, "output_tokens": 30}})
	}))
	defer api.Close()
	conf := t.TempDir()
	account := filepath.Join(conf, "lolo", "suno")
	if err := os.MkdirAll(account, 0700); err != nil {
		t.Fatal(err)
	}
	auth, _ := json.Marshal(map[string]any{"ClientID": "fixture", "Access": "fixture", "Expires": time.Now().Add(time.Hour)})
	if err := os.WriteFile(filepath.Join(account, "account.json"), auth, 0600); err != nil {
		t.Fatal(err)
	}
	buildFixtureWorker(t, source, api.URL, "",
		fixtureReplacement{"internal/features/suno/account.go", `const Endpoint = "https://api.suno.com/mcp"`, fmt.Sprintf("const Endpoint = %q", provider.URL)},
		fixtureReplacement{"internal/features/suno/hosting.go", `exec.CommandContext(ctx, hostingExecutable(bin), args...)`, `exec.CommandContext(ctx, "/usr/bin/false")`})
	withLiveAgentEnv(t, []string{"OPENAI_API_KEY=fixture", "BOTBIN_TOKEN=fixture", "XDG_CONFIG_HOME=" + conf, "XDG_CACHE_HOME=" + conf, "HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost,::1"}, func(s *session, ask liveMention) {
		if _, err := s.g.DB.Exec("DELETE FROM tool_policy WHERE network=? AND rule=?", s.g.DB.Network, toolspec.Song.Name); err != nil {
			t.Fatal(err)
		}
		answer, calls := ask("Tester", "#fixture", "Lolo, write a sung reggae hip-hop song about fixing Go bugs.")
		if !strings.Contains(answer, link) || strings.Contains(answer, failedTake) || !slices.Contains(calls, toolspec.Song.Name) || creates.Load() != 2 {
			t.Fatal(answer, calls, creates.Load())
		}
		answer, calls = ask("Tester", "#fixture", "Lolo, how many times did you try Suno for that song?")
		if !strings.Contains(answer, "second attempt") || !slices.Contains(calls, toolspec.TaskActivity.Name) {
			t.Fatal(answer, calls)
		}
	})
}
