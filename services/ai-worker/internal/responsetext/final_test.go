package responsetext

import (
	"encoding/json"
	"testing"

	"github.com/openai/openai-go/v3/responses"
)

func TestFinalIgnoresCommentaryAndHonorsRefusal(t *testing.T) {
	for _, tc := range []struct{ output, want string }{
		{`[{"type":"message","phase":"commentary","content":[{"type":"output_text","text":"draft"}]},{"type":"message","phase":"final_answer","content":[{"type":"output_text","text":"a"},{"type":"output_text","text":"b"}]}]`, "ab"},
		{`[{"type":"message","content":[{"type":"output_text","text":"draft"}]},{"type":"message","content":[{"type":"output_text","text":"final"}]}]`, "final"},
		{`[{"type":"message","phase":"commentary","content":[{"type":"output_text","text":"draft only"}]}]`, ""},
		{`[{"type":"message","content":[{"type":"output_text","text":"discard"}]},{"type":"message","phase":"final_answer","content":[{"type":"refusal","refusal":"declined"}]}]`, ""},
	} {
		var r responses.Response
		if err := json.Unmarshal([]byte(tc.output), &r.Output); err != nil {
			t.Fatal(err)
		}
		if got := Final(&r); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}
