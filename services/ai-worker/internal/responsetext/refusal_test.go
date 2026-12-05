package responsetext

import (
	"encoding/json"
	"errors"
	"testing"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"
)

func TestRefusalRequiresProviderEvidence(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want bool
	}{
		{ErrRefusal, true},
		{&sdk.Error{StatusCode: 400, Code: "moderation_blocked"}, true},
		{&sdk.Error{StatusCode: 400, Code: "invalid_prompt", Message: "Invalid prompt: your prompt was flagged as potentially violating our usage policy."}, true},
		{&sdk.Error{StatusCode: 400, Code: "invalid_prompt", Message: "Unsupported input."}, false},
		{&sdk.Error{StatusCode: 400, Code: "invalid_value", Message: "Invalid value for parameter 'content_filter'."}, false},
		{&sdk.Error{StatusCode: 404, Code: "model_not_found"}, false},
		{errors.New("content_policy_violation"), false},
	} {
		if got := IsRefusal(tt.err); got != tt.want {
			t.Errorf("IsRefusal(%v) = %t, want %t", tt.err, got, tt.want)
		}
	}
	for _, tt := range []struct {
		wire string
		want bool
	}{
		{`{"status":"failed","error":{"code":"bio_policy"}}`, true},
		{`{"status":"incomplete","incomplete_details":{"reason":"content_filter"}}`, true},
		{`{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"}}`, false},
		{`{"status":"completed","output":[{"type":"message","phase":"final_answer","content":[{"type":"refusal","refusal":"Declined."}]}]}`, true},
		{`{"status":"completed","output":[{"type":"message","phase":"commentary","content":[{"type":"refusal"}]},{"type":"message","content":[{"type":"output_text","text":"ok"}]}]}`, false},
	} {
		var resp responses.Response
		if err := json.Unmarshal([]byte(tt.wire), &resp); err != nil {
			t.Fatal(err)
		}
		if got := Refused(&resp); got != tt.want {
			t.Errorf("Refused(%s) = %t, want %t", tt.wire, got, tt.want)
		}
	}
}
