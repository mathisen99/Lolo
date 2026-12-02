package websearch

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/openai/openai-go/v3/responses"
)

func TestCitationsAndCandidateSources(t *testing.T) {
	const reply = "https://example.org/discussion?sort=new#reply-2"
	var r responses.Response
	err := json.Unmarshal([]byte(`{"status":"incomplete","output":[
		{"type":"web_search_call","action":{"type":"search","sources":[{"url":"https://example.org/discussion"},{"url":"https://example.org/discussion?sort=new#reply-2"},{"url":"file:///notes"}]}},
		{"type":"web_search_call","action":{"type":"open_page","url":"https://example.org/other"}},
		{"type":"message","content":[{"type":"output_text","text":"Two accounts differ.","annotations":[{"type":"url_citation","url":"https://example.org/discussion?sort=new#reply-2","title":"A reply"}]}]}
	]}`), &r)
	if err != nil {
		t.Fatal(err)
	}
	f, urls := findings(&r)
	if !f.Incomplete || f.Text != "Two accounts differ." || !reflect.DeepEqual(f.Citations, []Source{{"A reply", reply}}) || !reflect.DeepEqual(f.Candidates, []Source{{"", "https://example.org/discussion"}, {"", "https://example.org/other"}}) || len(urls) != 3 {
		t.Fatal(f, urls)
	}
	r.Output = r.Output[:1]
	f, _ = findings(&r)
	if f.Text != "" || len(f.Citations) != 0 || len(f.Candidates) != 2 {
		t.Fatalf("discovery alone produced evidence: %+v", f)
	}
}
