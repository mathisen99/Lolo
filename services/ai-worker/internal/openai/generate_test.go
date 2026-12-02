package openai

import (
	"context"
	"encoding/json"
	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	v1 "lolo.local/contracts/v1"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGenerateContract(t *testing.T) {
	count := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count++
		var d map[string]any
		if err := json.NewDecoder(r.Body).Decode(&d); err != nil {
			t.Error(err)
			return
		}
		if d["model"] != "gpt-6.2-sol" || d["store"] != false || d["max_output_tokens"] != float64(3072) || d["reasoning"].(map[string]any)["effort"] != "medium" {
			t.Error("generation options")
		}
		if _, exists := d["instructions"]; exists {
			t.Error("reusable instructions appear after the cacheable prefix")
		}
		opts := d["prompt_cache_options"].(map[string]any)
		if opts["mode"] != "explicit" || opts["ttl"] != "30m" {
			t.Error(opts)
		}
		messages := d["input"].([]any)
		dev := messages[0].(map[string]any)
		user := messages[1].(map[string]any)
		if dev["role"] != "developer" || user["role"] != "user" {
			t.Error("incorrect input roles")
		}
		block := dev["content"].([]any)[0].(map[string]any)
		if block["prompt_cache_breakpoint"] == nil || !strings.Contains(block["text"].(string), "IRC bot") {
			t.Error(block)
		}
		pieces := user["content"].([]any)
		turn := pieces[len(pieces)-1].(map[string]any)
		if turn["prompt_cache_breakpoint"] != nil || !strings.Contains(turn["text"].(string), "hello") {
			t.Error("volatile turn boundary")
		}
		wire, _ := json.Marshal(messages)
		if strings.Contains(string(wire), "request-id") {
			t.Fatal("internal id in prompt")
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"id": "resp_test", "status": "completed", "output": []any{map[string]any{"type": "message", "content": []any{map[string]any{"type": "output_text", "text": "{\"answer\":\"Hi\",\"summary\":\"Hi\"}"}}}}, "usage": map[string]any{"input_tokens": 55, "input_tokens_details": map[string]int{"cached_tokens": 12, "cache_write_tokens": 7}, "output_tokens": 7}})
	}))
	defer server.Close()
	g := Generator{client: sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(server.URL+"/"), option.WithMaxRetries(0)), model: "gpt-6.2-sol"}
	q := v1.Request{ID: "request-id", Ask: v1.Line{Text: "hello"}}
	r := g.Generate(context.Background(), q)
	if r.Failure != "" || r.Answer != "Hi" || r.Usage.Input != 55 || r.Usage.Cached != 12 || r.Usage.CacheWrite != 7 || count != 1 {
		t.Fatal(r, count)
	}
	q.Ask.Text = strings.Repeat("界", 2000)
	if r = g.Generate(context.Background(), q); r.Failure != "question_too_long" || count != 1 {
		t.Fatal(r)
	}
}
