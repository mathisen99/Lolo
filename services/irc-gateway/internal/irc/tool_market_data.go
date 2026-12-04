package irc

import (
	"context"
	"slices"
	"time"

	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/trading"
)

func (g *Gateway) marketService() *trading.Service {
	g.exchangeOnce.Do(func() { g.exchange = trading.New(g.DB, g.Config.CryptoKey); g.exchange.SetSplits(g.Config.StockSplits) })
	return g.exchange
}

type marketResult struct {
	job    toolJob
	op     string
	result v1.ToolResult
}

func (s *session) marketLookup(j toolJob, a map[string]string) {
	if s.marketRunning >= 3 {
		s.toolDone(j, v1.ToolResult{Status: "limit"})
		return
	}
	s.marketRunning++
	ex := j.q.executions[j.call.CallID]
	ex.done = false
	j.q.executions[j.call.CallID] = ex
	sessionCtx := s.ai.ctx
	service := s.g.marketService()
	s.historyWG.Add(1)
	go func() {
		defer s.historyWG.Done()
		ctx, stop := context.WithTimeout(j.q.ctx, 20*time.Second)
		defer stop()
		cancelSession := context.AfterFunc(sessionCtx, stop)
		defer cancelSession()
		cancelRequest := context.AfterFunc(j.ctx, stop)
		defer cancelRequest()
		r := service.Lookup(ctx, a)
		select {
		case s.marketFinished <- marketResult{j, a["action"], r}:
		case <-sessionCtx.Done():
		}
	}()
}
func (s *session) finishMarket(done marketResult) {
	j := done.job
	s.marketRunning--
	ex := j.q.executions[j.call.CallID]
	ex.done = true
	j.q.executions[j.call.CallID] = ex
	j.q.stopProgressForTool(j.call.CallID)
	if j.ctx.Err() != nil || j.q.ctx.Err() != nil || s.ai.active[j.q.request.ID] != j.q || j.q.generated || !s.current(j.q) || !s.grants(j.q).Has(j.call.Name, done.op) {
		done.result = v1.ToolResult{Status: "not_permitted"}
	}
	s.marketToolDone(j, done.op, done.result)
}

func (s *session) marketToolDone(j toolJob, op string, r v1.ToolResult) {
	if r.Status == "ok" {
		for _, link := range r.SourceURLs {
			if (op == "open" || op == "bet" || link == trading.CryptoSource) && !slices.Contains(j.q.marketCredits, link) {
				j.q.marketCredits = append(j.q.marketCredits, link)
			}
		}
	}
	s.toolDone(j, r)
}
