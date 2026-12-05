package responsetext

import (
	"errors"
	"strings"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"
)

var ErrRefusal = errors.New("provider declined the request")

// Inspect only provider fields. Neither the rejected prompt nor the provider's
// diagnostic text belongs in the IRC notice.
func policyRejection(code, message string) bool {
	switch code {
	case "content_filter", "content_policy_violation", "moderation_blocked", "safety_violation", "safety_violations", "safety_policy_violation",
		"bio_policy", "misalignment_policy_violation", "image_content_policy_violation":
		return true
	case "invalid_prompt", "":
		message = strings.ToLower(strings.TrimSpace(message))
		message = strings.TrimPrefix(message, "invalid prompt: ")
		return strings.HasPrefix(message, "your prompt was flagged as potentially violating our usage policy") ||
			strings.HasPrefix(message, "your request was rejected as a result of our safety system") ||
			strings.HasPrefix(message, "your request was flagged by our safety system")
	}
	return false
}

func IsRefusal(err error) bool {
	var api *sdk.Error
	return errors.Is(err, ErrRefusal) || errors.As(err, &api) && policyRejection(api.Code, api.Message)
}

func Refused(r *responses.Response) bool {
	switch r.Status {
	case "failed":
		return policyRejection(string(r.Error.Code), r.Error.Message)
	case "incomplete":
		return r.IncompleteDetails.Reason == "content_filter"
	case "completed":
		if m := finalMessage(r); m != nil {
			for _, c := range m.Content {
				if c.Type == "refusal" {
					return true
				}
			}
		}
	}
	return false
}
