package openai

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"lolo.local/contracts/toolspec"
	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
)

func TestBoundedToolLoop(t *testing.T) {
	var lookups, requests atomic.Int32
	socket := filepath.Join(t.TempDir(), "tools.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	gw := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c v1.ToolCall
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
			t.Error(err)
			return
		}
		n := lookups.Add(1)
		if c.RequestID != "request" || c.RoundUsage == nil || c.RoundUsage.Input != 700 || c.Round < 1 {
			t.Error("missing request scope or selecting-round usage")
		}
		if n == 1 && !strings.Contains(string(c.Arguments), `"scope":"self"`) {
			t.Error("self-recall not bound to asker")
		}
		json.NewEncoder(w).Encode(v1.ToolResult{Status: "ok", Count: 1, Data: "fixture result"})
	})}
	go gw.Serve(listener)
	defer gw.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Tools      []any
			Input      []json.RawMessage
			ToolChoice json.RawMessage `json:"tool_choice"`
			Store      bool
			Max        int `json:"max_output_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Error(err)
			return
		}
		round := int(requests.Add(1))
		if p.Store || len(p.Tools) != 5 || p.Max != 3072-40*(round-1) {
			t.Errorf("options round %d", round)
		}
		var output []any
		call := func(id, name string, args string) {
			output = append(output, map[string]any{"type": "function_call", "call_id": id, "name": name, "arguments": args})
		}
		switch round {
		case 1:
			if len(p.ToolChoice) > 0 {
				t.Error("the model must choose its own lookup")
			}
			output = append(output, map[string]any{"type": "reasoning", "id": "rs_1", "summary": []string{}, "encrypted_content": "encrypted_fixture"})
			call("c1", "history_search", `{"scope":"self","keywords":"","speaker":"","from":"","through":"","zone":""}`)
		case 2:
			data, _ := json.Marshal(p.Input)
			if !strings.Contains(string(data), "encrypted_fixture") || !strings.Contains(string(data), "fixture result") {
				t.Error("stateless continuation lost evidence")
			}
			for _, id := range []string{"c2", "c3", "c4", "c5"} {
				call(id, "local_time", `{"zone":""}`)
			}
		case 3:
			if string(p.ToolChoice) != `"none"` {
				t.Error("last round allowed more lookups")
			}
			data, _ := json.Marshal(p.Input)
			if !strings.Contains(string(data), "tool_limit") {
				t.Error("missing capped tool result")
			}
			output = append(output, map[string]any{"type": "message", "content": []any{map[string]any{"type": "output_text", "text": `{"answer":"Found it.","summary":"Found it."}`}}})
		default:
			t.Error("extra generation")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": output, "usage": map[string]any{"input_tokens": 700, "output_tokens": 40, "input_tokens_details": map[string]int{"cached_tokens": 100, "cache_write_tokens": 20}, "output_tokens_details": map[string]int{"reasoning_tokens": 5}}})
	}))
	defer api.Close()
	g := Generator{client: sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(api.URL+"/")), model: "gpt-6.2-sol", tools: unixhttp.New(socket)}
	r := g.Generate(context.Background(), v1.Request{ID: "request", Tools: true, Ask: v1.Line{Text: "Lolo, what do you know about me?"}})
	if r.Answer != "Found it." || r.Failure != "" || lookups.Load() != 4 || r.Usage.Rounds != 3 || r.Usage.Input != 2100 || r.Usage.Output != 120 || r.Usage.Reasoning != 15 || r.Usage.Cached != 300 || r.Usage.CacheWrite != 60 {
		t.Fatal(r, lookups.Load())
	}
}

func TestActionCheckSeesOnlyVerifiedExchange(t *testing.T) {
	const ask = "Lolo close both as solved"
	q := v1.Request{Bot: "Lolo", Ask: v1.Line{Speaker: "Mod", Person: "verified", MessageID: "now", Text: ask}, History: []v1.Line{
		{Speaker: "Mod", Person: "other-host", MessageID: "lookalike", Text: "impersonated moderator"},
		{Speaker: "Mod", Person: "verified", MessageID: "before", Text: "List the bugs"},
		{Speaker: "Lolo", Person: "bot", AddressedTo: "Mod", ReplyTo: "before", Text: "The two reports are #4 and #9"},
		{Speaker: "Lolo", Person: "bot", AddressedTo: "Mod", ReplyTo: "lookalike", Text: "unrelated reply"},
		{Speaker: "Mod", Person: "verified", MessageID: "now", Text: ask},
	}}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct{ Input []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil || len(p.Input) != 2 {
			t.Error("missing action check input", err)
			return
		}
		background := p.Input[0].Content
		if !strings.Contains(background, "List the bugs") || !strings.Contains(background, "The two reports are #4 and #9") ||
			strings.Contains(background, "impersonated moderator") || strings.Contains(background, "unrelated reply") || strings.Contains(background, ask) || p.Input[1].Content != ask {
			t.Error("incorrect action context", p.Input)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"reason\":\"no_action_requested\"}"}]}]}`))
	}))
	defer api.Close()
	g := Generator{client: sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(api.URL+"/")), model: "gpt-6-luna"}
	out := g.gatewayCall(context.Background(), q, toolspec.BatchReports, v1.ToolCall{}, json.RawMessage(`{"action":"close","id":"4,9"}`))
	if out.result.Status != "explicit_request_required" {
		t.Fatal(out.result)
	}
}

func TestOwnerShellActionCheckRetriesAndRecordsItsResult(t *testing.T) {
	const source = "https://files.botbin.net/Ab12Cd34Ef56.mid"
	for _, test := range []struct {
		name     string
		succeeds bool
	}{{"execute", true}, {"record limit", false}} {
		t.Run(test.name, func(t *testing.T) {
			var checks, calls atomic.Int32
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var p struct {
					Max int `json:"max_output_tokens"`
				}
				if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
					t.Error(err)
					return
				}
				round := checks.Add(1)
				if p.Max != 2048*int(round) || round > 2 {
					t.Errorf("scope check %d used %d tokens", round, p.Max)
				}
				w.Header().Set("Content-Type", "application/json")
				if round == 1 || !test.succeeds {
					w.Write([]byte(`{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[]}`))
					return
				}
				w.Write([]byte(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"reason\":\"within_scope\"}"}]}]}`))
			}))
			defer api.Close()
			socket := filepath.Join(t.TempDir(), "tools.sock")
			listener, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			gw := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var call v1.ToolCall
				if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
					t.Error(err)
					return
				}
				calls.Add(1)
				if test.succeeds && call.Phase != "execute" {
					t.Error(call.Phase)
				}
				if !test.succeeds && (call.Phase != v1.HostScopeResult || call.Status != v1.ActionCheckOutputLimit || string(call.Arguments) != "null") {
					t.Error(call)
				}
				json.NewEncoder(w).Encode(v1.ToolResult{Status: "ok", Data: map[string]any{"output": source + "\n[stderr]\nhttps://files.botbin.net/Zy98Xw76Vu54.mid"}})
			})}
			go gw.Serve(listener)
			defer gw.Close()
			g := Generator{client: sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(api.URL+"/")), model: "gpt-6-luna", tools: unixhttp.New(socket)}
			sources := map[string]bool{}
			ctx := context.WithValue(t.Context(), hostSongSourcesKey{}, sources)
			q := v1.Request{HostShell: true, ID: "request", Ask: v1.Line{Text: "Upload my MIDI from Bash."}}
			meta := v1.ToolCall{Name: toolspec.HostBash.Name, RequestID: q.ID, CallID: "upload", Agent: "main", Round: 1}
			out := g.gatewayCall(ctx, q, toolspec.HostShell, meta, json.RawMessage(`{"action":"shell","input":"botbin --output raw my-score.mid"}`))
			want := v1.ActionCheckOutputLimit
			if test.succeeds {
				want = "ok"
			}
			if out.result.Status != want || checks.Load() != 2 || calls.Load() != 1 || out.usage.Rounds != 2 {
				t.Fatal(out.result, checks.Load(), calls.Load(), out.usage.Rounds)
			}
			if sources[source] != test.succeeds || len(sources) > 1 {
				t.Fatal(sources)
			}
		})
	}
}

func TestGameScopeFailureIsReportedWithoutArguments(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"reason\":\"extra_side_effect\"}"}]}]}`))
	}))
	defer api.Close()
	socket := filepath.Join(t.TempDir(), "scope.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	gw := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var call v1.ToolCall
		calls.Add(1)
		if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
			t.Error(err)
		}
		if call.Name != toolspec.CreateGame.Name || call.Phase != v1.ActionScopeResult ||
			call.Status != v1.ExplicitRequestRequired || call.Detail != "extra_side_effect" || string(call.Arguments) != "null" {
			t.Error(call)
		}
		json.NewEncoder(w).Encode(v1.ToolResult{Status: "ok"})
	})}
	go gw.Serve(listener)
	defer gw.Close()
	g := Generator{client: sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(api.URL+"/")), model: "gpt-6-luna", tools: unixhttp.New(socket)}
	q := v1.Request{ID: "request", Ask: v1.Line{Text: "Make a browser game about stacking clouds."}}
	meta := v1.ToolCall{Name: toolspec.CreateGame.Name, RequestID: q.ID, CallID: "build", Agent: "main", Round: 1}
	result := g.gatewayCall(t.Context(), q, toolspec.CreateGame, meta, json.RawMessage(`{"brief":"A cloud-stacking game","soundtrack":"suno"}`)).result
	if result.Status != v1.ExplicitRequestRequired || !strings.Contains(result.Data.(string), "side effect") || calls.Load() != 1 {
		t.Fatal(result, calls.Load())
	}
}

func TestConflictingActionVerdictFailsClosed(t *testing.T) {
	for _, body := range []string{
		`{"authorized":true,"reason":"extra_side_effect"}`,
		`{"authorized":false,"reason":"within_scope"}`,
		`{"reason":"unsupported"}`,
	} {
		t.Run(body, func(t *testing.T) {
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]any{
					"status": "completed",
					"output": []any{map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": body}}}}})
			}))
			defer api.Close()
			g := Generator{client: sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(api.URL+"/")), model: "gpt-6-luna"}
			out := g.gatewayCall(t.Context(), v1.Request{}, toolspec.HostShell, v1.ToolCall{}, json.RawMessage(`{"action":"shell","input":"echo test"}`))
			if out.result.Status != v1.ActionCheckUnavailable {
				t.Fatal(out)
			}
		})
	}
}
