package feedwatch

import (
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
	"testing"
)

func TestTopicGlueWordsDoNotTriggerClassification(t *testing.T) {
	w := state.FeedWatch{Topic: "News about AI and language models", Terms: "large language model, llm", Hints: "inference, tokenizer"}
	for _, tc := range []struct {
		headline     string
		match, known bool
	}{
		{"The latest news about rail and ferry timetables", false, true},
		{"Training a large language model", true, true},
		{"A tokenizer for minority languages", false, false},
		{"Mail system upgrade", false, true},
	} {
		m, k := localMatch(w, v1.FeedItem{Title: tc.headline})
		if m != tc.match || k != tc.known {
			t.Fatal(tc.headline, m, k)
		}
	}
	w.Hints = ""
	if m, k := localMatch(w, v1.FeedItem{Title: "AI compute demand climbs"}); m || k {
		t.Fatal("missed short topic term")
	}
}
