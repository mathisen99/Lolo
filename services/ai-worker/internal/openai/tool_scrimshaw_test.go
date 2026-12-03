package openai

import (
	"context"
	"encoding/json"
	"errors"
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
	"lolo.local/ai-worker/internal/features/artifacts"
	"lolo.local/ai-worker/internal/features/botbin"
	"lolo.local/ai-worker/internal/features/publicweb"
	"lolo.local/contracts/toolspec"
	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
)

type scrimshawPublishFunc func(context.Context, string) (botbin.ScrimshawReceipt, error)

func (f scrimshawPublishFunc) Publish(ctx context.Context, score string) (botbin.ScrimshawReceipt, error) {
	return f(ctx, score)
}

func TestScrimshawSharedScore(t *testing.T) {
	const url = "https://scores.example/final"
	const original = "title Test\r\ncomposer A. Reader\r\n# retain spelling and whitespace\r\n"
	const link = "https://botbin.net/site/aB0012cD3456"
	files := new(artifacts.Set)
	handle, err := files.Put(artifacts.File{Data: []byte(original), MIME: "text/plain"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(t.Context(), filesKey{}, files)
	q := v1.Request{History: []v1.Line{{Text: "Corrected score: " + url}}}
	for _, tc := range []struct {
		name, input, body, fetchError, denied, want string
		fetches, publishes                          int
	}{
		{name: "observed URL", input: url, body: original, want: "ok", fetches: 1, publishes: 1},
		{name: "imported text", input: handle, want: "ok", publishes: 1},
		{name: "unobserved URL", input: "https://scores.example/other", want: "source_url_not_observed"},
		{name: "permission revoked", input: url, denied: "not_permitted", want: "not_permitted"},
		{name: "missing raw score", input: url, fetchError: "file_unavailable", want: "scrimshaw_source_unavailable", fetches: 1},
		{name: "HTML paste viewer", input: url, body: "<!DOCTYPE html><title>Score</title>", want: "invalid_scrimshaw_score", fetches: 1},
		{name: "binary", input: url, body: "abc\x00def", want: "invalid_scrimshaw_score", fetches: 1},
		{name: "oversized", input: url, body: strings.Repeat("x", botbin.MaxScrimshawScore+1), want: "invalid_scrimshaw_score", fetches: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authorized := false
			fetches, publishes := 0, 0
			g := Generator{
				fetchFile: func(_ context.Context, ref string, limit int64) (publicweb.File, error) {
					fetches++
					if !authorized || ref != url || limit != botbin.MaxScrimshawScore {
						t.Fatal("invalid source access", ref, limit)
					}
					if tc.fetchError != "" {
						return publicweb.File{}, errors.New(tc.fetchError)
					}
					return publicweb.File{Bytes: []byte(tc.body)}, nil
				},
				scrimshaw: scrimshawPublishFunc(func(_ context.Context, score string) (botbin.ScrimshawReceipt, error) {
					publishes++
					if !authorized || score != original {
						t.Fatal("publisher received modified or unauthorized score")
					}
					return botbin.ScrimshawReceipt{URL: link}, nil
				}),
			}
			out, err := g.createScrimshaw(ctx, q, tc.input, func(_, _ string) error {
				if tc.denied != "" {
					return errors.New(tc.denied)
				}
				authorized = true
				return nil
			})
			status := out.result.Status
			if err != nil {
				status = err.Error()
			}
			if status != tc.want || fetches != tc.fetches || publishes != tc.publishes {
				t.Fatal(status, fetches, publishes)
			}
		})
	}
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
