package irc

import (
	"context"
	"strconv"
	"strings"
	"time"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/newsindex"
	"lolo.local/irc-gateway/internal/state"
)

func (g *Gateway) newsIndex() newsindex.Service {
	worker, _ := g.Worker.(newsindex.Worker)
	return newsindex.Service{DB: g.DB, Worker: worker, Daily: g.Config.NewsDaily}
}

type newsResult struct {
	job    toolJob
	result v1.ToolResult
}

func (s *session) newsTool(j toolJob, a map[string]string) {
	days, limit := 7, 5
	var err error
	if a["days"] != "" {
		days, err = strconv.Atoi(a["days"])
	}
	if err == nil && a["limit"] != "" {
		limit, err = strconv.Atoi(a["limit"])
	}
	text := strings.TrimSpace(a["query"])
	if err != nil || days < 1 || days > 30 || limit < 1 || limit > 10 || text == "" || len(text) > 512 || len(a["source"]) > 2048 || s.g.Trace.ChatText(text) != text {
		s.toolDone(j, v1.ToolResult{Status: "invalid_arguments"})
		return
	}
	if s.newsRunning >= 2 {
		s.toolDone(j, v1.ToolResult{Status: "limit"})
		return
	}
	until := j.q.started
	q := state.NewsQuery{Room: j.q.key, Source: a["source"], Text: text, Since: until.Add(-time.Duration(days) * 24 * time.Hour), Until: until, Limit: limit}
	request := ""
	if j.q.request.Metered {
		request = j.q.request.ID
	}
	ex := j.q.executions[j.call.CallID]
	ex.done = false
	j.q.executions[j.call.CallID] = ex
	svc := s.g.newsIndex()
	sessionCtx := s.ai.ctx
	s.newsRunning++
	s.historyWG.Add(1)
	go func() {
		defer s.historyWG.Done()
		ctx, stop := context.WithTimeout(j.q.ctx, 15*time.Second)
		defer stop()
		cancelRequest := context.AfterFunc(j.ctx, stop)
		defer cancelRequest()
		cancelSession := context.AfterFunc(sessionCtx, stop)
		defer cancelSession()
		result := svc.Search(ctx, q, request)
		select {
		case s.newsFinished <- newsResult{j, result}:
		case <-sessionCtx.Done():
		}
	}()
}
func (s *session) finishNews(n newsResult) {
	s.newsRunning--
	j := n.job
	ex := j.q.executions[j.call.CallID]
	ex.done = true
	j.q.executions[j.call.CallID] = ex
	j.q.stopProgressForTool(j.call.CallID)
	if j.ctx.Err() != nil || j.q.ctx.Err() != nil || s.ai.active[j.q.request.ID] != j.q || j.q.generated || !s.current(j.q) || !s.grants(j.q).Has(toolspec.NewsArchive.Name, "") {
		n.result = v1.ToolResult{Status: "not_permitted"}
	}
	s.toolDone(j, n.result)
}
