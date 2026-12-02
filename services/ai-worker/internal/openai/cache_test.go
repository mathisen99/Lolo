package openai

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/openai/openai-go/v3/responses"
	"lolo.local/ai-worker/internal/features/channelreply"
	v1 "lolo.local/contracts/v1"
)

func TestReuseHistoryAcrossMentions(t *testing.T) {
	build := func(q v1.Request, model string) responses.ResponseNewParams {
		t.Helper()
		parts, ok := channelreply.Prompt(q)
		if !ok {
			t.Fatal("test question exceeded the prompt budget")
		}
		params := responses.ResponseNewParams{Model: model}
		addPrompt(&params, parts)
		return params
	}
	q := v1.Request{Bot: "Lolo", Channel: "#test", Ask: v1.Line{Text: "First question?"}}
	for _, s := range []string{"one", "two", "three", "four"} {
		q.History = append(q.History, v1.Line{Speaker: "Ann", Text: s, Priority: 2})
	}
	old := build(q, "gpt-6.2-sol").Input.OfInputItemList[1].OfMessage.Content.OfInputItemContentList
	q.History[0].Priority = 6
	q.History = append(q.History, q.Ask, v1.Line{Speaker: "Lolo", Text: "First answer."})
	q.Ask.Text = "Follow-up?"
	q.Facts.Members = []string{"Bob"}
	q.ID = "new-id"
	newer := build(q, "gpt-6.2-sol").Input.OfInputItemList[1].OfMessage.Content.OfInputItemContentList
	end := len(old) - 2 // last history entry in the previous request
	if len(newer) != len(old)+2 {
		t.Fatal("expected two appended history entries")
	}
	for i := 0; i <= end; i++ {
		if old[i].OfInputText.Text != newer[i].OfInputText.Text {
			t.Fatalf("shared prefix changed at block %d", i)
		}
	}
	if old[end].OfInputText.PromptCacheBreakpoint.Mode != "explicit" || newer[end].OfInputText.PromptCacheBreakpoint.Mode != "explicit" {
		t.Fatal("prior history endpoint lost its cache lookup boundary")
	}
	var boundaries int
	for _, b := range newer {
		if b.OfInputText.PromptCacheBreakpoint.Mode == "explicit" {
			boundaries++
		}
	}
	if boundaries != 3 || newer[len(newer)-1].OfInputText.PromptCacheBreakpoint.Mode != "" {
		t.Fatal("expected three history boundaries before the latest turn")
	}
	alternate, err := json.Marshal(build(q, "gpt-5.4"))
	if err != nil || strings.Contains(string(alternate), "prompt_cache") {
		t.Fatal("older model received unsupported cache options", err)
	}
}
