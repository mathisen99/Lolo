package openai

import (
	"context"
	"lolo.local/ai-worker/internal/meter"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"sync"
)

// Reserve each search budget before launching reads. Hold publication until the reads finish.
func (g *Generator) batch(ctx context.Context, q v1.Request, calls []call, round int, remaining int64, used *int, seen map[string]bool, selected *v1.Usage, evidence mathEvidence) []outcome {
	results := make([]outcome, len(calls))
	permits := make(chan struct{}, 2)
	searchBudget := remaining - 1024
	if g.run != nil && g.run.depth > 0 {
		searchBudget = remaining - min(512, remaining/3)
	}
	var readCalls, writes, delegates []int
	caps := make([]int64, len(calls))
	contexts := make(map[int]context.Context)

	run := func(i int, c call, cap int64) {
		work := contexts[i]
		if work == nil {
			work = ctx
		}
		results[i] = g.runFunction(work, q, c, round, cap, selected, evidence)
	}
	var reads sync.WaitGroup
	for i, c := range calls {
		if *used >= g.toolLimit() || seen[c.id] || c.id == "" || (g.run != nil && !g.run.budget.Tool()) {
			results[i].result.Status = "tool_limit"
			continue
		}
		seen[c.id] = true
		(*used)++
		cap := int64(0)
		if c.name == "search_web" || c.name == "read_attachment" {
			cap = min(int64(1200), searchBudget)
			if cap < 256 {
				results[i].result.Status = "budget_limit"
				continue
			}
			searchBudget -= cap
		}
		spec, _ := toolspec.Find(c.name)
		if isTabAction(c) || c.name == toolspec.RevisePage.Name || changesState(spec, c.args) || c.name == toolspec.Botbin.Name || c.name == toolspec.PublishPage.Name {
			writes = append(writes, i)
			continue
		}
		if c.name == toolspec.Delegate.Name {
			delegates = append(delegates, i)
		}
		readCalls = append(readCalls, i)
		caps[i] = cap
	}
	if g.run != nil && len(delegates) > 0 {
		budgets := g.run.budget.Branches(len(delegates))
		for j, i := range delegates {
			contexts[i] = context.WithValue(ctx, branchKey{}, budgets[j])
			defer g.run.budget.Reclaim(budgets[j])
		}
	}
	if g.run != nil {
		for _, i := range readCalls {
			if calls[i].name == toolspec.Search.Name {
				work, release := meter.ReserveSearch(ctx, g.run.budget)
				contexts[i] = work
				defer release()
			}
		}
	}
	for _, i := range readCalls {
		c := calls[i]
		reads.Add(1)
		go func() {
			defer reads.Done()
			select {
			case permits <- struct{}{}:
				defer func() { <-permits }()
			case <-ctx.Done():
				results[i].result.Status = "timeout"
				return
			}
			run(i, c, caps[i])
		}()
	}
	reads.Wait()
	for _, i := range writes {
		run(i, calls[i], 0)
	}
	return results
}
