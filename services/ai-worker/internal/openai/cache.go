package openai

import (
	"strings"

	"github.com/openai/openai-go/v3/responses"
	"lolo.local/ai-worker/internal/features/channelreply"
)

// Use the GPT-6 policy for Lolo's default model and its dated snapshots.
// Other configured models retain provider-managed caching.
func addPrompt(p *responses.ResponseNewParams, parts channelreply.Parts) {
	explicit := strings.HasPrefix(p.Model, "gpt-6")
	if explicit {
		p.PromptCacheOptions = responses.ResponseNewParamsPromptCacheOptions{Mode: "explicit", Ttl: "30m"}
	}
	block := func(text string, boundary bool) responses.ResponseInputContentUnionParam {
		b := responses.ResponseInputContentParamOfInputText(text)
		if explicit && boundary {
			b.OfInputText.PromptCacheBreakpoint = responses.NewResponseInputTextPromptCacheBreakpointParam()
		}
		return b
	}
	developer := responses.ResponseInputMessageContentListParam{block(parts.Guidance, true)}
	context := responses.ResponseInputMessageContentListParam{block(parts.Channel, false)}
	for i, line := range parts.History {
		// An exchange normally appends the previous question and bot answer. Keep
		// those three recent boundaries addressable as the selected history grows.
		context = append(context, block(line, i >= len(parts.History)-3))
	}
	p.Input = responses.ResponseNewParamsInputUnion{OfInputItemList: responses.ResponseInputParam{
		responses.ResponseInputItemParamOfMessage(developer, "developer"),
		responses.ResponseInputItemParamOfMessage(context, "user"),
		responses.ResponseInputItemParamOfMessage(parts.Turn, "user"),
	}}
}
