package irc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"lolo.local/contracts/modelpolicy"
	"lolo.local/contracts/toolspec"
	"lolo.local/irc-gateway/internal/state"
)

// Exercise the real gateway callback and worker request sockets from a chosen
// worker checkout. Replace only the worker's pinned provider endpoint at build
// time. A dead external HTTP proxy also prevents accidental network fallback.
func TestWorkerBinaryChannelReplay(t *testing.T) {
	replayWorkerChannel(t, modelpolicy.Profile{})
}

func TestAstra63WorkerBinaryChannelReplay(t *testing.T) {
	replayWorkerChannel(t, modelpolicy.Profile{Model: modelpolicy.Astra63, Effort: "medium"})
}

func replayWorkerChannel(t *testing.T, profile modelpolicy.Profile) {
	t.Helper()
	source := os.Getenv("LOLO_REPLAY_WORKER_SOURCE")
	if source == "" {
		t.Skip("set LOLO_REPLAY_WORKER_SOURCE to an ai-worker module directory")
	}
	var calls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Model     string
			Reasoning struct{ Effort string }
			Input     json.RawMessage
			Tools     []struct{ Name string }
		}
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Error(err)
		}
		var o any
		message := func(body any) any {
			b, _ := json.Marshal(body)
			return map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": string(b)}}}
		}
		clock := func(id, zone string) any {
			args, _ := json.Marshal(map[string]string{"zone": zone})
			return map[string]string{"type": "function_call", "call_id": id, "name": "local_time", "arguments": string(args)}
		}
		round := calls.Add(1)
		if round >= 3 && profile.Model != "" && (p.Model != profile.Model || p.Reasoning.Effort != profile.Effort) {
			t.Errorf("answer round %d used %s / %s", round, p.Model, p.Reasoning.Effort)
		}
		switch round {
		case 1:
			o = message(map[string]any{"invited_responder": "", "choices": nil, "basis": "Silence requested", "recipient": map[string]string{"kind": "asker"}})
		case 2:
			o = message(map[string]any{"invited_responder": "Lolo", "choices": nil, "basis": "Speaker invites bot to answer the named member", "recipient": map[string]string{"kind": "named_recipient", "nick": "NewRelay"}})
		case 3:
			var hasClock bool
			for _, tool := range p.Tools {
				if tool.Name == "local_time" {
					hasClock = true
				}
				if tool.Name == "make_image" {
					t.Error("ungranted tool")
				}
			}
			if !hasClock || !strings.Contains(string(p.Input), "Swedish") {
				t.Error("missing grant or recipient preference")
			}
			o = clock("first", "Fixture/Unknown")
		case 4:
			if !strings.Contains(string(p.Input), "unknown_timezone") {
				t.Error("missing tool failure")
			}
			o = clock("second", "UTC")
		case 5:
			if !strings.Contains(string(p.Input), "date_time") {
				t.Error("missing successful tool result")
			}
			o = message(map[string]any{"answer": "Tiden är kontrollerad i UTC.", "summary": "Kontrollerat.", "python_verified": false, "math": false, "math_evidence": []string{}, "source_urls": []string{}, "show_sources": false})
		default:
			t.Error("unexpected provider round")
			http.Error(w, "extra call", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{o}, "usage": map[string]int{"input_tokens": 80, "output_tokens": 30}})
	}))
	defer api.Close()
	buildFixtureWorker(t, source, api.URL, "")
	withLiveAgentEnv(t, []string{"OPENAI_API_KEY=fixture", "BOTBIN_TOKEN=fixture", "BROWSERBASE_API_KEY=", "HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost,::1"}, func(s *session, ask liveMention) {
		if profile.Model != "" {
			settings := modelChoice(t, s, "#fixture", "tester!u@fixture", toolspec.ModelSettings.Name, map[string]string{
				"action": "default", "model": profile.Model, "effort": profile.Effort, "nick": "", "questions": "", "mode": "",
			})
			if settings.Status != "ok" {
				t.Fatal(settings)
			}
		}
		if err := s.g.DB.SetPreference(t.Context(), "newrelay!u@fixture", "newrelay!u@fixture", "language", "Swedish"); err != nil {
			t.Fatal(err)
		}
		first, _ := ask("Tester", "#fixture", "Lolo, please stay silent.")
		if first != "" {
			t.Fatal(first)
		}
		second, _ := ask("Tester", "#fixture", "Lolo, give NewRelay the time in UTC.")
		if second != "privmsg #fixture :newrelay: tiden är kontrollerad i utc." || calls.Load() != 5 {
			t.Fatal(second, calls.Load())
		}
		if profile.Model != "" {
			result := modelChoice(t, s, "#fixture", "tester!u@fixture", toolspec.TaskActivity.Name, map[string]string{
				"view": "inspect", "scope": "self", "reference": "", "query": "", "offset": "",
			})
			activity, ok := result.Data.(state.TaskActivity)
			if result.Status != "ok" || !ok || activity.Tools[toolspec.Clock.Name] != 2 || activity.ProviderCalls != 4 {
				t.Fatal(result)
			}
		}
	})
}

type fixtureReplacement struct{ path, before, after string }

func buildFixtureWorker(t *testing.T, source, endpoint, init string, extra ...fixtureReplacement) {
	t.Helper()
	dir := t.TempDir()
	generator := filepath.Join(source, "internal", "openai", "generate.go")
	src, err := os.ReadFile(generator)
	if err != nil {
		t.Fatal(err)
	}
	const pinned = `option.WithBaseURL("https://api.openai.com/v1/")`
	if strings.Count(string(src), pinned) != 1 {
		t.Fatal("worker provider initialization changed; verify fixture isolation")
	}
	patched := strings.Replace(string(src), pinned, `option.WithBaseURL("`+endpoint+`/")`, 1)
	if init != "" {
		const anchor = "return g\n}"
		if !strings.Contains(patched, anchor) {
			t.Fatal("fixture worker initializer changed")
		}
		patched = strings.Replace(patched, anchor, init+"\n"+anchor, 1)
	}
	replacement := filepath.Join(dir, "fixture_generator.go")
	if err = os.WriteFile(replacement, []byte(patched), 0600); err != nil {
		t.Fatal(err)
	}
	overlay := filepath.Join(dir, "overlay.json")
	files := map[string]string{generator: replacement}
	for _, change := range extra {
		path := filepath.Join(source, change.path)
		content, err := os.ReadFile(path)
		if err != nil || strings.Count(string(content), change.before) != 1 {
			t.Fatalf("fixture replacement does not match %s", change.path)
		}
		copy := filepath.Join(dir, filepath.Base(path))
		if err := os.WriteFile(copy, []byte(strings.Replace(string(content), change.before, change.after, 1)), 0600); err != nil {
			t.Fatal(err)
		}
		files[path] = copy
	}
	mapping, err := json.Marshal(map[string]any{"Replace": files})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(overlay, mapping, 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "worker")
	build := exec.CommandContext(t.Context(), "go", "build", "-overlay="+overlay, "-o", binary, "./cmd/lolo-worker")
	build.Dir = source
	build.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("fixture worker build: %v: %s", err, out)
	}
	t.Setenv("LOLO_LIVE_WORKER_BINARY", binary)
}

func TestRoutingRecoveryBinaryChannelReplay(t *testing.T) {
	source := os.Getenv("LOLO_REPLAY_WORKER_SOURCE")
	if source == "" {
		t.Skip("requires local worker source for isolated binary replay")
	}
	const followup = "Lolo and what if each model has its own specialty?"
	var calls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Input json.RawMessage }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !strings.Contains(string(req.Input), followup) {
			t.Error("missing follow-up", err)
		}
		var text string
		switch calls.Add(1) {
		case 1:
			// A connection lost before the provider returned a decision.
			panic(http.ErrAbortHandler)
		case 2:
			text = `{"invited_responder":"Lolo","choices":null,"basis":"Direct question","recipient":{"kind":"asker"}}`
		case 3:
			text = `{"answer":"You would still need a router.","summary":"Use a router.","source_urls":[],"show_sources":false}`
		default:
			t.Error("unexpected extra request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		msg := map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": text}}}
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{msg}, "usage": map[string]int{"input_tokens": 60, "output_tokens": 25}})
	}))
	defer api.Close()
	buildFixtureWorker(t, source, api.URL, "")
	withLiveAgentEnv(t, []string{"OPENAI_API_KEY=fixture", "BOTBIN_TOKEN=fixture", "HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost,::1"}, func(s *session, ask liveMention) {
		out, _ := ask("Tester", "#fixture", followup)
		if out != "privmsg #fixture :tester: you would still need a router." || calls.Load() != 3 {
			t.Fatal(out, calls.Load())
		}
		result := modelChoice(t, s, "#fixture", "tester!u@fixture", toolspec.TaskActivity.Name, map[string]string{"view": "inspect", "scope": "self", "query": "", "reference": "", "offset": ""})
		activity, ok := result.Data.(state.TaskActivity)
		if !ok || activity.ProviderCalls != 3 || activity.ToolStarts != 0 || activity.InputTokens != 120 || activity.OutputTokens != 50 {
			t.Fatal(result)
		}
	})
}
