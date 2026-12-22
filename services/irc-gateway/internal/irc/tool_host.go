package irc

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/control"
	"lolo.local/irc-gateway/internal/hostops"
	"lolo.local/irc-gateway/internal/state"
)

type hostCompletion struct {
	job    toolJob
	result hostops.Output
	status string
	links  []string
}

func (s *session) hostScopeResult(j toolJob) {
	if j.call.Name != toolspec.HostBash.Name || j.call.Agent != "main" || !j.q.request.HostShell ||
		!s.grants(j.q).Has(toolspec.HostBash.Name, "") {
		j.reply <- v1.ToolResult{Status: "not_permitted"}
		return
	}
	switch j.call.Status {
	case v1.ActionCheckOutputLimit, v1.ActionCheckUnavailable, v1.ExplicitRequestRequired:
		if !v1.ValidActionScopeReason(j.call.Detail) {
			j.reply <- v1.ToolResult{Status: "invalid_arguments"}
			return
		}
		s.activity(j.q, "authorization", "Owner Bash did not run", state.Event{Outcome: j.call.Status, Detail: j.call.Detail})
		j.reply <- v1.ToolResult{Status: "ok"}
	default:
		j.reply <- v1.ToolResult{Status: "invalid_arguments"}
	}
}

func (s *session) hostTool(j toolJob, a map[string]string) {
	role, err := s.g.DB.Role(j.q.mask)
	if err != nil || role != "owner" || !j.q.ownerVerified || j.q.page != nil || j.call.Agent != "main" || j.q.models == nil || j.q.models.plan.ReviewPrevious || !s.current(j.q) {
		s.toolDone(j, v1.ToolResult{Status: "not_permitted"})
		return
	}
	if _, active := j.q.models.agents["main"]; !active {
		s.toolDone(j, v1.ToolResult{Status: "not_permitted"})
		return
	}
	action, input := a["action"], a["input"]
	if action == "shell" && !j.q.request.HostShell {
		s.toolDone(j, v1.ToolResult{Status: "not_permitted"})
		return
	}
	if action == "list" && input == "" {
		names, err := hostops.Jobs()
		if err != nil {
			s.toolDone(j, v1.ToolResult{Status: "jobs_unavailable"})
			return
		}
		s.toolDone(j, v1.ToolResult{Status: "ok", Count: len(names), Data: names})
		return
	}
	if (action != "job" && action != "shell" && action != "diagnostics" && action != "ping") || strings.TrimSpace(input) == "" {
		s.toolDone(j, v1.ToolResult{Status: "invalid_arguments"})
		return
	}
	slots := s.hostShellSlots
	// Fresh diagnostics can repeat. Serialize host writes and avoid replaying a command.
	if action == "job" || action == "shell" {
		slots = s.hostJobSlot
		if j.q.hostCalls == nil {
			j.q.hostCalls = map[string]bool{}
		}
		key := action + "\x00" + input
		if j.q.hostCalls[key] {
			s.toolDone(j, v1.ToolResult{Status: "already_attempted"})
			return
		}
		j.q.hostCalls[key] = true
	}
	sessionCtx := s.ai.ctx
	deadline := j.q.request.Deadline
	go func() {
		ctx, cancel := context.WithCancel(j.q.ctx)
		stop := context.AfterFunc(j.ctx, cancel)
		defer cancel()
		defer stop()
		if action == "shell" && deadline > 0 {
			var stopShell context.CancelFunc
			ctx, stopShell = context.WithDeadline(ctx, time.UnixMilli(deadline).Add(-18*time.Second))
			defer stopShell()
		}
		output, status := hostops.Output{Exit: -1}, "cancelled"
		select {
		case slots <- struct{}{}:
			output, status = hostops.Run(ctx, action, input)
			<-slots
		case <-ctx.Done():
		}
		cleanHostOutput(s.g.Trace, &output)
		done := hostCompletion{job: j, result: output, status: status}
		done.links = hostPasteLinks(ctx, pasteInfoClient, action, status, output)
		select {
		case s.hostFinished <- done:
		case <-sessionCtx.Done():
		}
	}()
}

func cleanHostOutput(trace *control.Trace, out *hostops.Output) {
	// Do not release partial credential lines or multiline key material.
	if strings.Contains(out.Text, "PRIVATE KEY-----") {
		out.Text = ""
		out.Withheld = true
		return
	}
	if out.Truncated {
		end := strings.LastIndexByte(out.Text, '\n')
		if end < 0 {
			out.Withheld, out.Text = true, ""
			return
		}
		out.Text = out.Text[:end+1]
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimSuffix(out.Text, "\n"), "\n") {
		clean, ok := trace.HostLine(strings.TrimSuffix(line, "\r"))
		if !ok {
			out.Text = ""
			out.Withheld = true
			return
		}
		lines = append(lines, clean)
	}
	out.Text = strings.Join(lines, "\n")
}

func (s *session) finishHost(c hostCompletion) {
	c.job.finishExecution()
	r := v1.ToolResult{Status: c.status, Count: 1, Data: c.result}
	if c.job.q.ctx.Err() != nil || c.job.ctx.Err() != nil || !s.current(c.job.q) {
		r = v1.ToolResult{Status: "request_unavailable"}
	} else {
		r.ResourceURLs = c.links
		for _, link := range c.links {
			if !slices.Contains(c.job.q.knownLinks, link) {
				c.job.q.knownLinks = append(c.job.q.knownLinks, link)
			}
		}
	}
	s.activity(c.job.q, "tool_result", "Owner Bash finished", state.Event{Tool: toolspec.HostBash.Name, Detail: fmt.Sprintf("exit=%d truncated=%t", c.result.Exit, c.result.Truncated), DurationMS: time.Since(c.job.start).Milliseconds(), Outcome: r.Status})
	c.job.reply <- r
}
