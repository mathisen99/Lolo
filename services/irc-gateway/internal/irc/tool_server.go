package irc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"lolo.local/contracts/toolspec"
	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

type lookup struct {
	ctx   context.Context
	call  v1.ToolCall
	reply chan v1.ToolResult
}
type toolJob struct {
	lookup
	target userTarget
	q      *question
	start  time.Time
}

func (g *Gateway) runWithTools(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	g.toolRequests = make(chan lookup)
	srvDone, ircDone := make(chan error, 1), make(chan error, 1)
	go func() { srvDone <- unixhttp.Serve(ctx, v1.ToolSocket(), g.toolHandler(ctx)) }()
	go func() { ircDone <- g.run(ctx, g.dial) }()
	select {
	case err := <-srvDone:
		cancel()
		<-ircDone
		return err
	case err := <-ircDone:
		cancel()
		<-srvDone
		return err
	}
}
func (g *Gateway) toolHandler(ctx context.Context) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/meter", g.meter)
	handleTool := func(w http.ResponseWriter, r *http.Request) {
		limit := int64(32 << 10)
		if r.URL.Path == v1.GameToolPath {
			limit = v1.GamePayloadLimit
		}
		var c v1.ToolCall
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(&c); err != nil || c.RequestID == "" || (r.URL.Path == v1.GameToolPath && (c.Name != toolspec.CreateGame.Name || c.Phase != "execute")) {
			http.Error(w, "invalid call", 400)
			return
		}
		req := lookup{r.Context(), c, make(chan v1.ToolResult, 1)}
		select {
		case g.toolRequests <- req:
		case <-r.Context().Done():
			return
		case <-ctx.Done():
			return
		}
		select {
		case out := <-req.reply:
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(out)
		case <-r.Context().Done():
		case <-ctx.Done():
		}
	}
	mux.HandleFunc("POST /v1/tools", handleTool)
	mux.HandleFunc("POST "+v1.GameToolPath, handleTool)
	return mux
}

func (s *session) toolLookup(req lookup) {
	q := s.ai.active[req.call.RequestID]
	if req.ctx.Err() != nil || q == nil || q.ctx.Err() != nil || !q.request.Tools || q.generated || !s.current(q) {
		req.reply <- v1.ToolResult{Status: "request_unavailable"}
		return
	}
	if strings.HasPrefix(req.call.Phase, "model_") {
		req.reply <- s.modelPhase(q, req.call)
		return
	}
	if q.models != nil && q.models.plan.ReviewPrevious && (q.request.ToolAccess == nil || !q.request.ToolAccess.Has(req.call.Name, "")) {
		req.reply <- v1.ToolResult{Status: "not_permitted"}
		return
	}
	if req.call.Phase == "route_recall" {
		if !q.request.ChannelContext || q.models != nil || req.call.Name != toolspec.History.Name || req.call.Agent != "main" || len(q.executions) >= 2 {
			req.reply <- v1.ToolResult{Status: "not_permitted"}
			return
		}
	}
	if req.call.Agent != "" && req.call.Agent != "main" {
		if q.models == nil || q.models.agents[req.call.Agent] == 0 || !toolspec.ChildTool(req.call.Name, req.call.Operation, q.models.plan.Limits.Depth > q.models.agents[req.call.Agent]) {
			req.reply <- v1.ToolResult{Status: "not_permitted"}
			return
		}
	}
	j := toolJob{lookup: req, q: q, start: time.Now()}
	if req.call.Phase == "preflight" && q.request.ChannelContext && q.request.ToolAccess != nil && q.request.ToolAccess.Has(req.call.Name, "") {
		s.activity(q, "tool_result", "Tool input rejected · "+req.call.Name, state.Event{Tool: req.call.Name, Outcome: s.g.Trace.ChatText(req.call.Status)})
		req.reply <- v1.ToolResult{Status: "ok"}
		return
	}
	if req.call.Phase == v1.HostScopeResult {
		s.hostScopeResult(j)
		return
	}
	if req.call.Phase == v1.ActionScopeResult {
		s.actionScopeResult(j)
		return
	}
	if req.call.Phase == "execute" || req.call.Phase == "route_recall" {
		s.executeGateway(j)
		return
	}
	if req.call.Phase != "" {
		r := s.externalCall(q, req.call)
		if r.Status != "ok" {
			s.activity(q, "tool_result", "Tool request declined", state.Event{Tool: req.call.Name, Outcome: r.Status, Detail: req.call.Name})
		}
		req.reply <- r
		return
	}
	if q.request.ToolAccess != nil {
		req.reply <- v1.ToolResult{Status: "not_permitted"}
		return
	}
	if q.toolCount >= v1.MaxTools {
		s.toolDone(j, v1.ToolResult{Status: "limit"})
		return
	}
	q.toolCount++
	var args map[string]string
	if err := json.Unmarshal(req.call.Arguments, &args); err != nil || args == nil {
		s.toolDone(j, v1.ToolResult{Status: "invalid_arguments"})
		return
	}
	valid := false
	for _, spec := range toolspec.Legacy {
		if spec.Name != req.call.Name {
			continue
		}
		valid = len(args) == len(spec.Fields)
		for k, v := range args {
			if _, ok := spec.Fields[k]; !ok || len(v) > 200 {
				valid = false
			}
		}
		break
	}
	if !valid {
		s.toolDone(j, v1.ToolResult{Status: "invalid_arguments"})
		return
	}
	var details []string
	for _, key := range []string{"scope", "keywords", "speaker", "nick", "zone", "from", "through", "after"} {
		if value := s.g.Trace.ChatText(args[key]); value != "" {
			details = append(details, key+"="+value)
		}
	}
	usage := ""
	if u := req.call.RoundUsage; u != nil {
		usage = fmt.Sprintf("Selecting model call %d · input=%d cached=%d cache_write=%d output=%d reasoning=%d", req.call.Round, u.Input, u.Cached, u.CacheWrite, u.Output, u.Reasoning)
	}
	s.activity(q, "tool_start", "Looking up "+req.call.Name, state.Event{Tool: req.call.Name, Body: strings.Join(details, " "), Detail: usage, Outcome: "started"})
	s.readGateway(j, args)
}

func (s *session) readGateway(j toolJob, args map[string]string) {
	q := j.q
	var result v1.ToolResult
	switch j.call.Name {
	case toolspec.TaskActivity.Name:
		result = s.taskActivity(j, args)
	case toolspec.History.Name:
		s.startHistory(j, args)
		return
	case toolspec.AnswerSources.Name:
		result = s.answerSources(j, args["message_id"])
	case toolspec.BotStatus.Name:
		result = s.requestStatus(j, time.Now())
	case toolspec.Clock.Name:
		result = clockTool(time.Now(), args["zone"])
	case toolspec.Room.Name:
		result = s.roomTool(q, args)
	case toolspec.Owner.Name:
		result = s.ownerTool(q)
	case toolspec.Whois.Name:
		if j.call.Phase == "execute" && s.whoisAllowed(q, args["nick"]) {
			q.whoisTargets = append(q.whoisTargets, args["nick"])
		}
		s.startWhois(j, args["nick"])
		return
	}
	s.toolDone(j, result)
}
func (s *session) toolDone(j toolJob, r v1.ToolResult) {
	j.finishExecution()
	if j.q.ctx.Err() != nil || !s.current(j.q) {
		r = v1.ToolResult{Status: "request_unavailable"}
	}
	if j.q.request.ChannelContext && r.Status == "ok" && len(j.q.knownLinks)+len(j.q.artifactURLs) > 0 {
		b, _ := json.Marshal(r.Data)
		for _, link := range append(slices.Clip(j.q.knownLinks), j.q.artifactURLs...) {
			encoded, _ := json.Marshal(link)
			if bytes.Contains(b, encoded) && !slices.Contains(r.ResourceURLs, link) {
				r.ResourceURLs = append(r.ResourceURLs, link)
			}
		}
	}
	name := j.call.Name
	if name == toolspec.HostBash.Name {
		name = "owner host operation"
	}
	if r.Status == "invalid_arguments" {
		name = "invalid tool call"
	}
	s.activity(j.q, "tool_result", "Lookup finished · "+name, state.Event{Tool: j.call.Name, Detail: fmt.Sprintf("%d results in %d ms", r.Count, time.Since(j.start).Milliseconds()), Outcome: r.Status})
	j.reply <- r
}

// Only the job that started a gateway call can finish it. A rejected duplicate
// has a different reply channel even when it supplies the same call ID.
func (j toolJob) finishExecution() {
	ex, ok := j.q.executions[j.call.CallID]
	if ok && ex.gatewayReply == j.reply && j.reply != nil {
		j.q.stopProgressForTool(j.call.CallID)
		ex.done, ex.gatewayReply = true, nil
		j.q.executions[j.call.CallID] = ex
	}
}
