package openai

import (
	"context"
	"encoding/json"
	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"lolo.local/ai-worker/internal/features/browserbase"
	"lolo.local/contracts/toolspec"
	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type pairReader struct {
	started chan string
	release chan struct{}
}

func (p pairReader) Read(ctx context.Context, url, mode string, a browserbase.Authorize) (browserbase.Page, error) {
	if err := a("basic", url); err != nil {
		return browserbase.Page{}, err
	}
	p.started <- url
	select {
	case <-ctx.Done():
		return browserbase.Page{}, ctx.Err()
	case <-p.release:
	}
	return browserbase.Page{URL: url, Text: "verified " + url}, nil
}

type testPaste struct{ body string }

func (p *testPaste) Publish(_ context.Context, id, body string) (string, error) {
	p.body = body
	return "https://botbin.net/fixture", nil
}

type testPage struct{ html, tier string }

func (p *testPage) Publish(_ context.Context, doc, tier string) (string, error) {
	p.html, p.tier = doc, tier
	return "https://botbin.net/site/aB0012cD3456", nil
}
func TestAgentResearchThenPublish(t *testing.T) {
	for _, name := range []string{toolspec.Botbin.Name, toolspec.PublishPage.Name} {
		t.Run(name, func(t *testing.T) { checkAgentPublication(t, name) })
	}
}
func checkAgentPublication(t *testing.T, publisher string) {
	const doc = "<h1>Version two</h1><button>Compare</button>"
	link := "https://botbin.net/fixture"
	if publisher == toolspec.PublishPage.Name {
		link = "https://botbin.net/site/aB0012cD3456"
	}
	socket := filepath.Join(t.TempDir(), "g")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var starts, ends atomic.Int32
	gate := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c v1.ToolCall
		json.NewDecoder(r.Body).Decode(&c)
		if c.RequestID != "question" || c.CallID == "" {
			t.Error("unscoped call")
		}
		if c.Phase == "authorize" {
			starts.Add(1)
		} else {
			ends.Add(1)
		}
		result := v1.ToolResult{Status: "ok"}
		if c.Name == toolspec.PublishPage.Name && c.Phase == "authorize" {
			result.Data = "standard"
		}
		if c.Name == publisher && c.Phase == "finish" && c.Detail != link {
			t.Error("gateway did not receive confirmed link", c.Detail)
		}
		json.NewEncoder(w).Encode(result)
	})}
	go gate.Serve(ln)
	defer gate.Close()
	var rounds atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Tools   []struct{ Name, Type string }
			Input   json.RawMessage
			Max     int `json:"max_output_tokens"`
			ToolCap int `json:"max_tool_calls"`
		}
		json.NewDecoder(r.Body).Decode(&p)
		var output []any
		call := func(id, name string, a map[string]string) {
			b, _ := json.Marshal(a)
			output = append(output, map[string]any{"type": "function_call", "call_id": id, "name": name, "arguments": string(b)})
		}
		msg := func(body string) {
			output = append(output, map[string]any{"type": "message", "content": []any{map[string]any{"type": "output_text", "text": body}}})
		}
		if len(p.Tools) == 1 && p.Tools[0].Type == "web_search" {
			if p.ToolCap != 1 {
				t.Error("legacy search limit", p.ToolCap)
			}
			if string(p.Input) != `"project releases"` {
				t.Error("channel data reached search")
			}
			output = append(output, map[string]any{"type": "web_search_call", "action": map[string]any{"type": "search", "sources": []any{map[string]string{"type": "url", "url": "https://example.com/releases"}}}})
			msg("release index")
		} else {
			grants := toolspec.Policy{}.Grants("admin")
			delete(grants, toolspec.Scrimshaw.Name)
			if len(p.Tools) != len(advertised(grants, false, v1.Request{})) {
				t.Errorf("catalog: %v", p.Tools)
			}
			switch rounds.Add(1) {
			case 1:
				call("find", "search_web", map[string]string{"query": "project releases"})
			case 2:
				if !strings.Contains(string(p.Input), "release index") {
					t.Error("search result missing")
				}
				for _, id := range []string{"one", "two"} {
					call(id, "read_page", map[string]string{"mode": "fetch", "url": "https://example.com/" + id})
				}
			case 3:
				for _, id := range []string{"one", "two"} {
					if !strings.Contains(string(p.Input), "verified https://example.com/"+id) {
						t.Error("missing page", id)
					}
				}
				if publisher == toolspec.PublishPage.Name {
					call("publish", publisher, map[string]string{"html": doc, "verification": "none"})
				} else {
					call("publish", publisher, map[string]string{"content": "Use version two.", "purpose": "requested", "verification": "none"})
				}
			case 4:
				if !strings.Contains(string(p.Input), link) {
					t.Error("missing paste")
				}
				msg(`{"answer":"` + link + `","summary":"Use version two."}`)
			default:
				t.Error("unexpected round")
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": output, "usage": map[string]int{"input_tokens": 50, "output_tokens": 10}})
	}))
	defer api.Close()
	p := pairReader{make(chan string, 2), make(chan struct{})}
	paste := new(testPaste)
	page := new(testPage)
	g := Generator{client: sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(api.URL+"/")), model: "gpt-6.2-sol", tools: unixhttp.New(socket), browser: p, paste: paste, pages: page}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	finished := make(chan v1.Reply, 1)
	grants := toolspec.Policy{}.Grants("admin")
	go func() {
		finished <- g.Generate(ctx, v1.Request{ID: "question", Tools: true, ToolAccess: &grants, Ask: v1.Line{Text: "compare and paste"}})
	}()
	for range 2 {
		select {
		case <-p.started:
		case <-time.After(3 * time.Second):
			close(p.release)
			t.Fatal("independent reads did not overlap")
		}
	}
	close(p.release)
	reply := <-finished
	if reply.Failure != "" || reply.PasteURL != link || reply.Usage.Rounds != 5 || reply.Usage.Output != 50 || starts.Load() != 4 || ends.Load() != 4 {
		t.Fatal(reply, starts.Load(), ends.Load())
	}
	switch publisher {
	case toolspec.Botbin.Name:
		if paste.body != "Use version two." {
			t.Fatal("wrong paste content", paste.body)
		}
	case toolspec.PublishPage.Name:
		if page.html != doc || page.tier != "standard" {
			t.Fatal("wrong page document or tier", page)
		}
	}

}
