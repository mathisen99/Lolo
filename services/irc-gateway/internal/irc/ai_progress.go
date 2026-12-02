package irc

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/ircformat"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/addressing"
	"lolo.local/irc-gateway/internal/state"
)

const (
	activeProgressDelay = 30 * time.Second
	progressDelay       = 45 * time.Second
)

type progressState struct {
	ctx        context.Context
	cancel     context.CancelFunc
	result     <-chan v1.ProgressReply
	line       string
	activeCall string
	queued     bool
	dispatched bool
	attempts   int
	retryAt    time.Time
}

// Choose the longest-running call, retaining its exact operation and identity.
// The display request never receives the tool's arguments or logged detail.
func (q *question) progressTool() (string, *v1.ProgressTool) {
	var call string
	var oldest execution
	for id, e := range q.executions {
		if !e.done && (call == "" || e.start.Before(oldest.start) || (e.start.Equal(oldest.start) && id < call)) {
			call, oldest = id, e
		}
	}
	if call == "" {
		return "", nil
	}
	return call, &v1.ProgressTool{Name: oldest.name, Operation: oldest.operation}
}

func (q *question) stopProgressForTool(call string) {
	if q.progress.activeCall == call && q.progress.cancel != nil {
		q.progress.cancel()
	}
}

func (s *session) tickProgress(q *question, now time.Time, queued bool) {
	p := &q.progress
	if q.undecided() || q.generated || q.timedOut || q.ctx.Err() != nil || p.dispatched {
		return
	}
	if p.ctx == nil || p.ctx.Err() != nil {
		wait := now.Sub(q.started)
		if wait < activeProgressDelay || (queued && wait < progressDelay) || s.g.Worker == nil ||
			p.attempts >= 2 || now.Before(p.retryAt) {
			return
		}
		call, activeTool := q.progressTool()
		if !queued && activeTool == nil {
			return
		}
		if !s.current(q) {
			return
		}
		prefs := q.request.Facts.ReplyPreferences
		if queued {
			var err error
			prefs, err = s.g.DB.ReplyPreferences(q.ctx, q.mask)
			if err != nil {
				return
			}
		}
		qry := v1.ProgressRequest{ReplyPreferences: prefs, ID: q.request.ID, Metered: q.request.Metered, Question: addressing.Body(q.request.Ask.Text, q.request.Bot, s.mapping), Queued: queued, WaitSeconds: int(wait.Seconds()), ActiveTool: activeTool}
		ctx, cancel := context.WithTimeout(q.ctx, 12*time.Second)
		result := make(chan v1.ProgressReply, 1)
		*p = progressState{ctx: ctx, cancel: cancel, result: result, activeCall: call, queued: queued,
			attempts: p.attempts + 1, retryAt: now.Add(activeProgressDelay)}
		go func() {
			r, err := s.g.Worker.Progress(ctx, qry)
			if err != nil {
				r = v1.ProgressReply{ID: qry.ID, Failure: "worker_unavailable"}
			}
			result <- r
		}()
		return
	}
	if p.ctx.Err() != nil {
		return
	}
	select {
	case r := <-p.result:
		p.result = nil
		// Keep progress out of permanent channel memory. Only one clean public
		// line from the matching request can reach the IRC writer.
		if r.ID == q.request.ID && r.Failure == "" && r.Text == "" {
			s.activity(q, "progress_skipped", "No public update needed", state.Event{Outcome: "quiet"})
			p.cancel()
			return
		}
		line := s.g.Trace.ChatText(strings.TrimSpace(r.Text))
		lines := ircformat.Lines("", line, s.limit(q))
		if r.ID != q.request.ID || r.Failure != "" || len(lines) != 1 || strings.Contains(line, "://") {
			s.activity(q, "progress_skipped", "Progress update unavailable", state.Event{Outcome: "skipped", Detail: r.Failure})
			p.cancel()
			return
		}
		// A status update is optional. Reserve channel highlights for delivery.
		for _, key := range addressing.NickWords(girc.StripRaw(lines[0]), s.mapping) {
			if _, present := s.members[q.key][key]; present {
				s.activity(q, "progress_skipped", "Progress update named a channel member", state.Event{Outcome: "quiet"})
				p.cancel()
				return
			}
		}
		p.line = lines[0]
		s.activity(q, "progress_usage", "Wrote a progress update", state.Event{Outcome: "generated", Detail: fmt.Sprintf("input=%d cached=%d output=%d reasoning=%d", r.Usage.Input, r.Usage.Cached, r.Usage.Output, r.Usage.Reasoning)})
	default:
	}
	if p.line == "" {
		return
	}
	if !s.current(q) {
		p.cancel()
		return
	}
	select {
	case s.w.aiOut <- aiPacket{id: "progress/" + q.request.ID, line: "PRIVMSG " + q.request.Channel + " :" + p.line, ctx: p.ctx}:
		p.dispatched = true
	default:
	}
}
func (s *session) progressWritten(id string) {
	record := func(q *question) bool {
		if q.request.ID != id || !q.progress.dispatched {
			return false
		}
		s.recordDelivery(q, q.mask)
		s.activity(q, "progress", "Sent progress update", state.Event{Direction: "out", Outcome: "sent", Body: q.progress.line})
		q.progress.cancel()
		return true
	}
	for _, q := range s.ai.active {
		if record(q) {
			return
		}
	}
	for _, q := range s.ai.queue {
		if record(q) {
			return
		}
	}
}
