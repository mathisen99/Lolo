package irc

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/lrstanley/girc"
	"golang.org/x/net/publicsuffix"
	"lolo.local/contracts/ircformat"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/addressing"
	"lolo.local/irc-gateway/internal/state"
)

const progressDelay = v1.ProgressDelay

// Keep public progress independent of private arguments and diagnostic text.
var progressPhrase = regexp.MustCompile(`^[\pL\pN][\pL\pM\pN .+’'-]*$`)
var progressDomain = regexp.MustCompile(`(?i)(?:[a-z0-9-]+\.)+[a-z]{2,63}\b`)

func (s *session) progressSubject(q *question, phrase string) string {
	if phrase == "" || len(phrase) > 160 || !progressPhrase.MatchString(phrase) || s.g.Trace.ChatText(phrase) != phrase {
		return ""
	}
	// Match whole words in public prose. A substring of a link, path, or
	// email address in a mention is not a public subject for this purpose.
	if !strings.Contains(" "+v1.ProgressQuestion(q.request.Ask.Text)+" ", " "+phrase+" ") {
		return ""
	}
	return phrase
}

// Page authorizations carry the current URL, optionally preceded by the read mode.
func progressPageSite(detail string) string {
	_, raw, found := strings.Cut(detail, " ")
	if !found {
		raw = detail
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if _, icann := publicsuffix.PublicSuffix(host); !icann {
		return ""
	}
	site, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil || progressDomain.FindString(site) != site {
		return ""
	}
	return site
}

// A bare domain is useful evidence of where a page is being checked. Only
// the observed site may appear, without a path, query, credentials or port.
func progressSitesAllowed(line, site string) bool {
	if strings.ContainsAny(line, "/@\\") {
		return false
	}
	for _, span := range progressDomain.FindAllStringIndex(line, -1) {
		if !strings.EqualFold(line[span[0]:span[1]], site) || strings.HasPrefix(line[span[1]:], "?") ||
			strings.HasPrefix(line[span[1]:], "#") || strings.HasPrefix(line[span[1]:], ":") {
			return false
		}
	}
	return true
}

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
	return call, &v1.ProgressTool{Name: oldest.name, Operation: oldest.operation, Subject: oldest.subject, Site: oldest.site}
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
		if wait < progressDelay || s.g.Worker == nil ||
			p.attempts >= 2 || now.Before(p.retryAt) {
			return
		}
		call, activeTool := q.progressTool()
		answering := !queued && activeTool == nil && q.models != nil
		if answering {
			_, answering = q.models.agents["main"]
		}
		if !queued && activeTool == nil && !answering {
			return
		}
		if !s.current(q) {
			return
		}
		facts := q.request.Facts
		if queued {
			var err error
			facts, err = s.replySettings(q)
			if err != nil {
				return
			}
		}
		qry := v1.ProgressRequest{ReplyPreferences: facts.ReplyPreferences, ChannelRules: facts.ChannelRules, ID: q.request.ID, Metered: q.request.Metered, Question: addressing.Body(q.request.Ask.Text, q.request.Bot, s.mapping), Queued: queued, Answering: answering, WaitSeconds: int(wait.Seconds()), ActiveTool: activeTool}
		ctx, cancel := context.WithTimeout(q.ctx, 12*time.Second)
		result := make(chan v1.ProgressReply, 1)
		*p = progressState{ctx: ctx, cancel: cancel, result: result, activeCall: call, queued: queued,
			attempts: p.attempts + 1, retryAt: now.Add(progressDelay)}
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
		if r.ID != q.request.ID || r.Failure != "" || len(lines) != 1 || !progressSitesAllowed(line, q.executions[p.activeCall].site) {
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
