package openai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/responses"
	"lolo.local/ai-worker/internal/features/citations"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
)

func TestAnswerRetainsSourcesAndDisplaysThemOnRequest(t *testing.T) {
	const link = "https://example.org/paper#section"
	const unmatched = "https://example.org/unused"
	evidence := citations.Set{link: true}
	for _, tc := range []struct {
		name, answer, summary string
		sources, retained     []string
		show                  bool
		visible               int
	}{
		{"show requested link", "Finding.", "Finding.", []string{link}, []string{link}, true, 1},
		{"already cited", "Finding. [Paper](" + link + ")", "Finding.", []string{link}, []string{link}, true, 1},
		{"save without printing", "Finding.", "Finding.", []string{link}, []string{link}, false, 0},
		{"unknown source", "Finding.", "Finding.", []string{unmatched}, nil, true, 0},
		{"mixed citations", "[Finding](" + unmatched + ").", "Finding. <" + unmatched + ">", []string{unmatched, link}, []string{link}, true, 1},
		{"summary fallback", unmatched, "Finding.", []string{unmatched}, nil, false, 0},
		{"citation only", unmatched, "", []string{unmatched}, nil, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := json.Marshal(map[string]any{"answer": tc.answer, "summary": tc.summary, "source_urls": tc.sources, "show_sources": tc.show})
			if err != nil {
				t.Fatal(err)
			}
			output := []map[string]any{{"type": "message", "content": []map[string]string{{"type": "output_text", "text": string(body)}}}}
			data, err := json.Marshal(output)
			if err != nil {
				t.Fatal(err)
			}
			response := responses.Response{Status: "completed"}
			if err := json.Unmarshal(data, &response.Output); err != nil {
				t.Fatal(err)
			}
			var reply v1.Reply
			readAnswer(&reply, &response, evidence, nil)
			if tc.name == "citation only" {
				if reply.Failure != "citation_unverified" || reply.Answer != "" {
					t.Fatal(reply)
				}
				return
			}
			if reply.Failure != "" || reply.Answer == "" || !slices.Equal(reply.SourceURLs, tc.retained) ||
				strings.Count(reply.Answer, link) != tc.visible || strings.Count(reply.Summary, link) != tc.visible ||
				strings.Contains(reply.Answer, unmatched) || strings.Contains(reply.Summary, unmatched) {
				t.Fatal(reply)
			}
		})
	}
}

func TestAgentDeliversFinalReplyWhenCitationWasUnverified(t *testing.T) {
	var calls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"answer\":\"A basic player is feasible. [Repository](https://example.org/unread)\",\"summary\":\"A basic player is feasible.\",\"math\":false,\"source_urls\":[\"https://example.org/unread\"],\"show_sources\":true}"}]}]}`))
	}))
	defer api.Close()
	grants := toolspec.Grants{}
	g := &Generator{client: sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(api.URL+"/"))}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	q := v1.Request{ID: "final", ToolAccess: &grants, ReplyBytes: 390}
	reply := g.agent(ctx, q, responses.ResponseNewParams{})
	if calls.Load() != 1 || reply.Failure != "" || !strings.Contains(reply.Answer, "A basic player is feasible.") ||
		strings.Contains(reply.Answer, "https://") || len(reply.SourceURLs) != 0 {
		t.Fatal(calls.Load(), reply)
	}
}

func TestTextOnlyRevisionOfRejectedSource(t *testing.T) {
	for _, repeat := range []bool{false, true} {
		calls := 0
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			var params struct {
				Input  json.RawMessage
				Choice string `json:"tool_choice"`
			}
			if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
				t.Error(err)
			}
			answer := "https://invalid.example/unseen"
			links := []string{answer}
			if calls == 2 {
				if !strings.Contains(string(params.Input), "recipient's language") || params.Choice != "none" {
					t.Error("revision did not preserve the language or tool limit")
				}
				if !repeat {
					answer = "Jag kunde inte bekräfta källan."
					links = nil
				}
			}
			if calls > 2 {
				t.Error("unbounded source revision")
			}
			body, _ := json.Marshal(map[string]any{"answer": answer, "source_urls": links, "summary": "", "show_sources": true})
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": string(body)}}}}})
		}))
		grants := toolspec.Grants{toolspec.Clock.Name: nil}
		g := Generator{client: sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(api.URL+"/")), model: "fixture"}
		q := v1.Request{ToolAccess: &grants, Ask: v1.Line{Text: "Svara på svenska. Vilken källa?"}}
		reply := g.Generate(t.Context(), q)
		api.Close()
		if calls != 2 || (repeat && (reply.Failure != "citation_unverified" || reply.Answer != "")) || (!repeat && reply.Answer != "Jag kunde inte bekräfta källan.") {
			t.Fatal(calls, reply)
		}
	}
}
