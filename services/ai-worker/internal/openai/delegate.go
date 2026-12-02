package openai

import (
	"context"
	"encoding/json"
	"lolo.local/ai-worker/internal/features/artifacts"
	"lolo.local/ai-worker/internal/features/attachment"
	"lolo.local/ai-worker/internal/meter"
	"lolo.local/contracts/modelpolicy"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"slices"
)

type branchKey struct{}

func (g *Generator) delegate(ctx context.Context, q v1.Request, id, task, model, effort string) outcome {
	if model == "" {
		model = modelpolicy.Luna
	}
	if effort == "" {
		effort = "medium"
	}
	budget, _ := ctx.Value(branchKey{}).(*meter.Budget)
	if budget == nil {
		return outcome{result: v1.ToolResult{Status: "budget_limit"}}
	}
	tokens, _, _ := budget.Available()
	if tokens < 128 {
		return outcome{result: v1.ToolResult{Status: "budget_limit"}}
	}
	p := modelpolicy.Profile{Model: model, Effort: effort}
	if !p.Valid() || len(task) > 3500 {
		return outcome{result: v1.ToolResult{Status: "invalid_arguments"}}
	}
	args, _ := json.Marshal(modelpolicy.Launch{Agent: id, Parent: g.run.id, Profile: p})
	var ack v1.ToolResult
	if g.tools.Post(ctx, "/v1/tools", v1.ToolCall{RequestID: q.ID, Phase: "model_launch", Arguments: args}, &ack) != nil {
		return outcome{result: v1.ToolResult{Status: "gateway_unavailable"}}
	}
	if ack.Status != "ok" {
		return outcome{result: ack}
	}
	scoped := *g
	scoped.model = model
	scoped.run = &agentExecution{id: id, depth: g.run.depth + 1, plan: g.run.plan, budget: budget}
	access := toolspec.ResearchGrants(*q.ToolAccess, scoped.run.depth < g.run.plan.Limits.Depth)
	child := v1.Request{ID: q.ID, Bot: q.Bot, Channel: q.Channel, Ask: v1.Line{Speaker: "coordinator", Text: task}, Tools: true, ToolAccess: &access}
	if files, _ := ctx.Value(filesKey{}).(*artifacts.Set); files != nil {
		scoped.run.files = files.Selected(task)
	}
	scoped.run.attachments = map[string]bool{}
	for _, url := range attachment.Links(task) {
		if attachment.Shared(q, url) && (g.run.depth == 0 || g.run.attachments[url] || slices.Contains(q.ResourceURLs, url)) {
			scoped.run.attachments[url] = true
		}
	}
	r := scoped.generate(meter.ForAgent(ctx, id, p, budget), child, p, "Report source URLs alongside factual findings. Other agents may consume your result.")
	scoped.endAgent(ctx, q.ID, r.Failure)
	links := r.SourceURLs
	for _, o := range scoped.run.observations {
		for _, link := range o.Sources {
			if !slices.Contains(links, link) {
				links = append(links, link)
			}
		}
	}
	if r.Failure != "" {
		return outcome{result: v1.ToolResult{Status: r.Failure, SourceURLs: links, Data: map[string]any{"agent": id, "observations": scoped.run.observations, "python_receipts": scoped.run.math.results()}}, usage: r.Usage}
	}
	return outcome{result: v1.ToolResult{Status: "ok", Count: 1, SourceURLs: links, Data: map[string]any{"agent": id, "model": model, "effort": effort, "findings": r.Answer, "observations": scoped.run.observations, "python_receipts": scoped.run.math.results()}}, usage: r.Usage, math: scoped.run.math}
}
