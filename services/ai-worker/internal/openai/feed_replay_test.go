package openai

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"lolo.local/ai-worker/internal/features/publicweb"
	"lolo.local/contracts/toolspec"
	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
)

func TestDiscoveredFeedArticleCanBeOpenedAndCited(t *testing.T) {
	const article = "https://news.example.org/article"
	for _, legacy := range []bool{false, true} {
		socket := filepath.Join(t.TempDir(), "gate")
		l, err := net.Listen("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		gate := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var c v1.ToolCall
			if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
				t.Error(err)
			}
			result := v1.ToolResult{Status: "ok"}
			if c.Phase == "execute" && c.Name == toolspec.ReadFeed.Name {
				result.Data = map[string]any{"items": []v1.FeedItem{{URL: article, Title: "Index entry"}}}
				if !legacy {
					result.ResourceURLs = []string{article}
				}
			}
			json.NewEncoder(w).Encode(result)
		})}
		go gate.Serve(l)
		calls := 0
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			var p struct{ Input json.RawMessage }
			json.NewDecoder(r.Body).Decode(&p)
			var output any
			switch calls {
			case 1:
				output = map[string]string{"type": "function_call", "name": "read_feed", "call_id": "f", "arguments": `{"source":"hackernews:top","limit":"1"}`}
			case 2:
				if !strings.Contains(string(p.Input), article) {
					t.Error("missing discovered article")
				}
				args, _ := json.Marshal(map[string]string{"url": article, "mode": "raw", "cursor": "", "find": ""})
				output = map[string]string{"type": "function_call", "name": "read_page", "call_id": "p", "arguments": string(args)}
			default:
				if calls != 3 || !strings.Contains(string(p.Input), "Fixture article body") {
					t.Error("missing article observation")
				}
				draft, _ := json.Marshal(map[string]any{"answer": "Fixture article body.", "summary": "Verified.", "source_urls": []string{article}, "show_sources": true})
				output = map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": string(draft)}}}
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{output}})
		}))
		reads := 0
		g := Generator{client: sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(api.URL+"/")), tools: unixhttp.New(socket), inspectSource: func(_ context.Context, link string, _ bool, _ string) (publicweb.Sample, error) {
			reads++
			if link != article {
				t.Error(link)
			}
			return publicweb.Sample{Text: "Fixture article body"}, nil
		}}
		grants := toolspec.Grants{toolspec.ReadFeed.Name: nil, toolspec.Page.Name: {"basic"}}
		q := v1.Request{ID: "ask", Channel: "#fixture", ChannelContext: true, Ask: v1.Line{Speaker: "Reader", Text: "Lolo, read today's top story and give its source."}, ToolAccess: &grants}
		reply := g.Generate(t.Context(), q)
		api.Close()
		gate.Close()
		if reply.Failure != "" || reads != 1 || len(reply.SourceURLs) != 1 || reply.SourceURLs[0] != article || !strings.Contains(reply.Answer, article) {
			t.Fatal(legacy, reads, reply)
		}
	}
}

func TestParticipationRouterAdvertisesOnlyGrantedHistoryScope(t *testing.T) {
	for _, scope := range []string{"self", "channel"} {
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var p struct {
				Tools []struct {
					Parameters struct {
						Properties struct{ Scope struct{ Enum []string } }
					}
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
				t.Error(err)
			}
			if len(p.Tools) != 1 || len(p.Tools[0].Parameters.Properties.Scope.Enum) != 1 || p.Tools[0].Parameters.Properties.Scope.Enum[0] != scope {
				t.Error(p)
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": `{"invited_responder":""}`}}}}})
		}))
		g := Generator{client: sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(api.URL+"/"))}
		grants := toolspec.Grants{toolspec.History.Name: {scope}}
		reply := g.routed(t.Context(), v1.Request{ID: "router", Bot: "Lolo", Channel: "#fixture", ToolAccess: &grants, ChannelContext: true, Participation: true})
		api.Close()
		if !reply.Silent {
			t.Fatal(reply)
		}
	}
}
