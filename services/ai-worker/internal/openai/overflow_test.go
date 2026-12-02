package openai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
)

func TestOversizedDraftCanBeRewrittenWithoutPublishing(t *testing.T) {
	var rounds int
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Input  json.RawMessage
			Choice json.RawMessage `json:"tool_choice"`
		}
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Error(err)
		}
		rounds++
		answer := strings.Repeat("Long draft. ", 60)
		if rounds == 2 {
			if !strings.Contains(string(p.Input), "exceeds the IRC delivery format") || len(p.Choice) != 0 {
				t.Error("missing feedback or forced tool choice")
			}
			answer = "A shorter answer."
		}
		body, _ := json.Marshal(map[string]any{"answer": answer, "summary": "Short version.", "math": false})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "content": []any{map[string]any{"type": "output_text", "text": string(body)}}}}})
	}))
	defer api.Close()
	grants := toolspec.Policy{}.Grants("normal")
	paste := new(testPaste)
	g := Generator{model: "gpt-6.2-sol", client: sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(api.URL+"/")), paste: paste}
	r := g.Generate(context.Background(), v1.Request{Ask: v1.Line{Speaker: "Tester", Text: "Lolo, tell me about it."}, ReplyBytes: 60, ToolAccess: &grants})
	if rounds != 2 || r.Answer != "A shorter answer." || r.Failure != "" || paste.body != "" {
		t.Fatal(rounds, r, paste.body)
	}
}
