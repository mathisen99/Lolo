package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"lolo.local/ai-worker/internal/features/artifacts"
	"lolo.local/ai-worker/internal/features/modelrouting"
	"lolo.local/ai-worker/internal/meter"
	"lolo.local/ai-worker/internal/responsetext"
	"lolo.local/contracts/modelpolicy"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"time"
)

type agentExecution struct {
	hostImages   map[string]bool
	files        *artifacts.Set
	observations []observation
	math         mathEvidence
	attachments  map[string]bool
	id           string
	depth        int
	plan         modelpolicy.Plan
	budget       *meter.Budget
}

func (g *Generator) toolLimit() int {
	if g.run != nil {
		return v1.ToolLimit(g.run.plan.Limits)
	}
	return v1.MaxTools
}
func (g *Generator) routed(ctx context.Context, q v1.Request) v1.Reply {
	fail := v1.Reply{ID: q.ID, Failure: "model_routing_unavailable"}

	var lookup *modelrouting.Recall
	var recallCalls int
	if q.ChannelContext && q.ToolAccess != nil && q.ToolAccess.Has(toolspec.History.Name, "") {
		routingRequest := q
		routingRequest.OwnerUserTargets = false
		lookup = &modelrouting.Recall{Tool: advertised(toolspec.Grants{toolspec.History.Name: (*q.ToolAccess)[toolspec.History.Name]}, false, routingRequest)[0]}
		lookup.Search = func(ctx context.Context, id string, args json.RawMessage) v1.ToolResult {
			var r v1.ToolResult
			c := v1.ToolCall{RequestID: q.ID, Phase: "route_recall", Agent: "main", Name: toolspec.History.Name, CallID: id, Round: 1, Arguments: args}
			if g.tools.Post(ctx, "/v1/tools", c, &r) != nil {
				return v1.ToolResult{Status: "gateway_unavailable"}
			}
			lines := v1.HistoryLines(r)
			for i := range lines {
				lines[i].Priority = 2
			}
			q.History = v1.MergeLines(q.History, lines)
			return r
		}
	}
	route, usage, err := modelrouting.Select(ctx, g.client, q, lookup)
	if lookup != nil {
		recallCalls = lookup.Calls
	}
	fail.Usage = usage
	if err != nil {
		if responsetext.IsRefusal(err) {
			fail.Failure = "provider_refusal"
		}
		return fail
	}
	if route.Silent {
		return v1.Reply{ID: q.ID, Silent: true, Usage: usage}
	}
	var ack struct {
		Status string
		Data   modelpolicy.Plan
	}
	// Ask the gateway to authorize the owner's existing output allowance.
	// A smaller explicit limit still travels unchanged.
	if q.OwnerBudget && route.Limits.Output == 0 {
		route.Limits.Output = modelpolicy.OwnerMaxOutput
	}
	if q.OwnerBudget && q.HostShell && !route.ReviewPrevious {
		// The gateway caps the plan and verifies the owner. Explicit smaller
		// limits remain binding. Unused capacity incurs no provider calls.
		if route.Limits.Seconds == 0 {
			route.Limits.Seconds = modelpolicy.OwnerMaxSeconds
		}
		if route.Limits.Rounds == 0 {
			route.Limits.Rounds = modelpolicy.MaxRounds
		}
		if route.Limits.Tools == 0 {
			route.Limits.Tools = modelpolicy.MaxTools
		}
	}
	args, _ := json.Marshal(route)
	if g.tools.Post(ctx, "/v1/tools", v1.ToolCall{RequestID: q.ID, Phase: "model_route", Arguments: args}, &ack) != nil || ack.Status != "ok" || !ack.Data.Main.Valid() {
		return fail
	}
	plan := ack.Data
	q.ResolveRecipient = plan.RecipientUnresolved && q.ChannelContext
	scoped := *g
	scoped.model = plan.Main.Model
	scoped.run = &agentExecution{id: "main", plan: plan, budget: meter.NewBudget(int64(plan.Limits.Output)-usage.Output-192, max(0, v1.ToolLimit(plan.Limits)-recallCalls), max(0, v1.RoundLimit(plan.Limits)-recallCalls))}
	work, stop := context.WithTimeout(ctx, time.Duration(plan.Limits.Seconds)*time.Second)
	defer stop()
	note := fmt.Sprintf("This question's main model is %s at %s reasoning. You can use up to %d child launches, nesting depth %d. Plan backward from the requested deliverable. Give each child a distinct focused job, and use their returned evidence or partial observations before deciding what remains. Keep enough capacity to verify, deliver and explain the result. Decide if delegation is useful, honor requested model mixes and consult model_info for execution history. Only mention execution settings when relevant. %s", plan.Main.Model, plan.Main.Effort, plan.Limits.Children, plan.Limits.Depth, plan.Notice)
	if q.Facts.ApprovedPage != "" {
		note += " The original asker’s page has been approved. Build the page described in approved_page_brief and deliver the confirmed viewer link to the asker. Approval covers this document only."
	}
	if plan.ReplyTo != "" {
		q.Facts.ReplyTo = plan.ReplyTo
		q.Facts.ReplyPreferences = plan.RecipientPreferences
		note += " Write the answer directly to the verified person in facts.reply_to. Apply their saved presentation preferences silently without disclosing the stored rules. The gateway supplies their nick prefix. The original ask is still the sole source of authorization."
	}
	if plan.ReviewPrevious && q.ToolAccess != nil {
		q.InspectionOnly = true
		local := toolspec.ReviewGrants(*q.ToolAccess)
		q.ToolAccess = &local
		note += " Explain the previous outcome using recorded evidence and available status tools. If evidence is missing, describe the gap. This question authorizes reviewing the outcome only."
	}
	if plan.Notice != "" && !plan.RecipientUnresolved {
		empty := toolspec.Grants{}
		q.ToolAccess = &empty
	}
	reply := scoped.generate(meter.ForAgent(work, "main", plan.Main, scoped.run.budget), q, plan.Main, note)
	scoped.endAgent(ctx, q.ID, reply.Failure)
	if reply.Failure == "model_authorization_changed" && ctx.Err() == nil {
		reply = scoped.explainDenial(ctx, q, reply)
	}
	addUsage(&reply.Usage, usage)
	return reply
}
func (g *Generator) endAgent(ctx context.Context, request, failure string) {
	status := "completed"
	if failure != "" {
		status = "failed"
	}
	var r v1.ToolResult
	done, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_ = g.tools.Post(done, "/v1/tools", v1.ToolCall{RequestID: request, Phase: "model_finish", Agent: g.run.id, Status: status, Detail: failure}, &r)
}
