package openai

import (
	"context"
	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"
	"lolo.local/ai-worker/internal/features/attachment"
	"lolo.local/ai-worker/internal/features/citations"
	"lolo.local/ai-worker/internal/responsetext"
	"lolo.local/contracts/ircformat"
	v1 "lolo.local/contracts/v1"
)

// Give the coordinator one bounded opportunity to explain a partial outcome,
// without sending an unchecked draft or allowing more external actions.
func (g *Generator) explainVerificationGap(ctx context.Context, q v1.Request, reply v1.Reply, p responses.ResponseNewParams, sources citations.Set) v1.Reply {
	if g.run == nil || g.run.depth > 0 || ctx.Err() != nil {
		return unverifiedMath(reply)
	}
	p.ToolChoice = responses.ResponseNewParamsToolChoiceUnion{}
	if len(p.Tools) > 0 {
		p.ToolChoice.OfToolChoiceMode = sdk.Opt(responses.ToolChoiceOptionsNone)
	}
	p.MaxOutputTokens = sdk.Int(512)
	p.Input.OfInputItemList = append(p.Input.OfInputItemList, responses.ResponseInputItemParamOfMessage("A verified calculation could not be completed. Give a brief useful answer in the speaker's language from the successful tool outputs already available. Identify the specific unfinished work and why. Omit unchecked derived figures and claims of completed publication. Describe only the verification that actually occurred.", "developer"))
	resp, err := g.answerResponse(ctx, &reply, p)
	if err != nil {
		if responsetext.IsRefusal(err) {
			return v1.Reply{ID: q.ID, Usage: reply.Usage, Failure: "provider_refusal"}
		}
		return unverifiedMath(reply)
	}
	if needsEvidence, _ := (mathEvidence(nil)).mathDraft(resp); resp.Status != "completed" || needsEvidence {
		return unverifiedMath(reply)
	}
	reply.Failure = ""
	readAnswer(&reply, resp, sources, requestFiles(ctx), attachment.AvailableLinks(q)...)
	if reply.Failure != "" {
		return unverifiedMath(reply)
	}
	return reply
}

const compactDraft = "Your draft will not fit IRC. Rewrite it as at most three short IRC lines. Keep the evidence the speaker asked for, including requested source links, concrete quantities, units and limitations. Drop background and decorative emphasis before dropping the figures."
const correctPaste = "A Botbin paste URL in the draft does not match the observed links. Preserve the answer in the recipient's language and fit it into three IRC lines. Copy the exact relevant viewer URL from the successful tool results, including the case of its ID. Omit the link if the evidence is ambiguous."

// One text-only pass. Preserve the original answer for the gateway's normal
// delivery checks if the revision fails, exceeds the limit or loses evidence.
func (g *Generator) reviseFinal(ctx context.Context, q v1.Request, reply v1.Reply, p responses.ResponseNewParams, evidence mathEvidence, sources citations.Set, instruction string) v1.Reply {
	if len(p.Tools) > 0 {
		p.ToolChoice.OfToolChoiceMode = sdk.Opt(responses.ToolChoiceOptionsNone)
	}
	p.MaxOutputTokens = sdk.Int(512)
	p.Input.OfInputItemList = append(p.Input.OfInputItemList, responses.ResponseInputItemParamOfMessage(instruction, "developer"))
	resp, err := g.answerResponse(ctx, &reply, p)
	if err != nil {
		if responsetext.IsRefusal(err) {
			return v1.Reply{ID: q.ID, Usage: reply.Usage, Failure: "provider_refusal"}
		}
		return reply
	}
	compact := reply
	readAnswer(&compact, resp, sources, requestFiles(ctx), attachment.AvailableLinks(q)...)
	if needsEvidence, supported := evidence.mathDraft(resp); compact.Failure == "" && (!needsEvidence || supported) && len(ircformat.Lines(q.ReplyNick(), compact.Answer, q.ReplyBytes)) > 0 {
		return compact
	}
	return reply
}
