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
	"time"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"lolo.local/ai-worker/internal/features/botbin"
	"lolo.local/contracts/toolspec"
	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
)

type scrimshawPublishFunc func(context.Context, string) (botbin.ScrimshawReceipt, error)

func (f scrimshawPublishFunc) Publish(ctx context.Context, score string) (botbin.ScrimshawReceipt, error) {
	return f(ctx, score)
}

func TestScrimshawAgentRepairsRejectedScore(t *testing.T) {
	const link = "https://botbin.net/site/aB0012cD3456"
	var finishes, rounds atomic.Int32
	path := filepath.Join(t.TempDir(), "tools.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	gateway := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var call v1.ToolCall
		if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
			t.Error(err)
		}
		if call.Name != toolspec.Scrimshaw.Name || call.RequestID != "music" {
			t.Error(call)
		}
		if call.Phase == "finish" {
			n := finishes.Add(1)
			if n == 1 && (call.Status != "invalid_scrimshaw_score" || call.Detail != "") ||
				n == 2 && (call.Status != "ok" || call.Detail != link) {
				t.Error(call)
			}
		}
		_ = json.NewEncoder(w).Encode(v1.ToolResult{Status: "ok"})
	})}
	go gateway.Serve(listener)
	t.Cleanup(func() { _ = gateway.Close() })

	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var params json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
			t.Error(err)
		}
		round := rounds.Add(1)
		var output map[string]any
		switch round {
		case 1, 2:
			if !strings.Contains(string(params), toolspec.Scrimshaw.Name) {
				t.Error("missing score tool")
			}
			score := "lead | C4 |"
			if round == 2 {
				if !strings.Contains(string(params), "bar holds 16 steps") {
					t.Error("missing compiler diagnostic")
				}
				score = "lead | C4--------------- |"
			}
			args, _ := json.Marshal(map[string]string{"score": score})
			output = map[string]any{"type": "function_call", "call_id": score, "name": toolspec.Scrimshaw.Name, "arguments": string(args)}
		case 3:
			if !strings.Contains(string(params), link) {
				t.Error("missing publication receipt")
			}
			output = map[string]any{"type": "message", "content": []map[string]string{{"type": "output_text", "text": `{"answer":"The tavern theme is ready.","summary":"The tavern theme is ready."}`}}}
		default:
			t.Error("unexpected model round")
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{output}, "usage": map[string]int{"output_tokens": 40}})
	}))
	defer provider.Close()

	var published int
	g := Generator{
		client: sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(provider.URL+"/")), tools: unixhttp.New(path),
		scrimshaw: scrimshawPublishFunc(func(_ context.Context, score string) (botbin.ScrimshawReceipt, error) {
			if score == "lead | C4 |" {
				invalid := &botbin.InvalidScore{Errors: []botbin.ScoreDiagnostic{{Line: 5, Message: "bar holds 16 steps"}}}
				return botbin.ScrimshawReceipt{}, invalid
			}
			if score != "lead | C4--------------- |" {
				t.Fatal(score)
			}
			published++
			return botbin.ScrimshawReceipt{URL: link, ExpiresAt: time.Now().Add(time.Hour)}, nil
		}),
	}
	grants := toolspec.Grants{toolspec.Scrimshaw.Name: {}}
	reply := g.Generate(context.Background(), v1.Request{ID: "music", Tools: true, ToolAccess: &grants, Ask: v1.Line{Text: "Lolo, play a Scrimshaw tavern theme"}})
	if reply.Failure != "" || published != 1 || finishes.Load() != 2 || rounds.Load() != 3 {
		t.Fatal(reply, published, finishes.Load(), rounds.Load())
	}
}
