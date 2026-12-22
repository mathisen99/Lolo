package irc

import (
	"context"
	"crypto/rand"
	"fmt"
	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/addressing"
	"lolo.local/irc-gateway/internal/control"
	"lolo.local/irc-gateway/internal/state"
	"maps"
	"strings"
	"time"
)

func (s *session) chat(channel, nick, mask string, e *girc.Event, role string, arrived time.Time) {
	if s.ai == nil {
		return
	}
	key := s.fold(channel)
	room := s.info[key]
	if room == nil {
		return
	}
	canTrigger := role != "ignored"
	raw := e.Last()
	text, explicit := s.g.Trace.MentionText(raw, s.mapping)
	if text == "" {
		if canTrigger && addressing.Mention(girc.StripRaw(raw), s.nick, s.mapping) {
			reason := "Skipped a mention rejected by the private-content or command filter"

			s.skipped(channel, nick, reason)
		}
		return
	}
	now := time.Now()
	stamp := now
	if at, err := time.Parse(time.RFC3339Nano, e.Tags["time"]); err == nil && !at.After(now.Add(90*time.Second)) {
		stamp = at
	}
	msg := e.Tags["msgid"]
	if msg == "" {
		msg = rand.Text()
	}
	mention := addressing.Mention(text, s.nick, s.mapping)
	if mention && !canTrigger {
		s.skipped(channel, nick, "Ignored speaker")
		mention = false
	}
	var admission state.Admission
	if mention {
		var err error
		admission, err = s.g.DB.AdmitMention(mask, key, msg, now)
		if err != nil {
			admission = state.Admission{Reason: "reply_protection_unavailable"}
		}
		if admission.Reason == "duplicate_message" {
			return
		}
	}
	if room.history == nil {
		room.history = s.recentHistory(key, msg, now, stamp)
	}
	line := v1.Line{Speaker: nick, Person: s.g.DB.MemoryPerson(key, mask), Time: stamp.UTC().Format(time.RFC3339Nano), Text: text, MessageID: msg}
	first, _, _ := strings.Cut(text, " ")
	target := strings.TrimRight(first, ":,")
	if target != first {
		if _, ok := s.members[key][s.fold(target)]; ok {
			line.AddressedTo = s.displayName(key, s.fold(target))
		}
	}
	parent, found := s.g.DB.ServerParent(key, e.Tags["+reply"])
	if found {
		line.ReplyTo = parent.MessageID
		line.AddressedTo = parent.Speaker
	}
	if q := s.collectingMention(room, mask, arrived); canTrigger && q != nil {
		switch {
		case mention:
			q.collectUntil = time.Time{}
		case q.acceptsFollowup(line, e.Tags["+reply"]):
			if _, duplicate := s.g.DB.Parent(key, e.Tags["msgid"]); duplicate {
				return
			}
			s.appendFollowup(q, line, e.Tags["msgid"], explicit, now)
		}
	}
	s.remember(key, s.fold(nick), e.Tags["msgid"], stamp, line)
	room.history.Add(now, line)
	if mention {
		q := &question{key: key, mask: mask, explicitMasks: explicit, nick: nick, room: room, started: now, request: v1.Request{Participation: s.g.toolRequests != nil, ID: rand.Text(), Bot: s.nick, Channel: channel, Ask: line}}
		q.ownerVerified = role == "owner"
		if s.enabled["account-tag"] {
			account := e.Tags["account"]
			q.tradeAccount = s.fold(account)
			if account == "*" {
				q.tradeAccount = ""
			}
			q.tradeIdentityKnown = q.tradeAccount != "" || s.g.Config.Bouncer == nil
		}
		if !admission.Allowed {
			s.skipProtectedMention(q, admission)
			return
		}
		s.activity(q, "question", "Asked Lolo", state.Event{Direction: "in", Body: text, Outcome: "received"})
		q.collectUntil = now.Add(s.g.Config.MentionWait)
		if !s.enqueueQuestion(q) {
			return
		}
	}
	s.startQuestions()
}
func (s *session) billNewQuestion(q *question) error {
	// Approved builds claim their ledger at dispatch.
	if q.page != nil {
		return nil
	}
	return s.g.DB.BillChannelMention(q.request.ID, q.mask, q.request.Channel, q.started, q.key, q.request.Ask.MessageID, s.g.Config.PublicRequestsDaily)
}

// Keep capacity for other speakers. The host is only a shared rate limit,
// never a source of permissions or a key for another speaker's data.
func (s *session) hostQueueFull(q *question) bool {
	if q.ownerVerified || q.page != nil {
		return false
	}
	host := addressing.Host(q.mask)
	count := 0
	for _, pending := range s.ai.active {
		if addressing.Host(pending.mask) == host {
			count++
		}
	}
	for _, pending := range s.ai.queue {
		if addressing.Host(pending.mask) == host {
			count++
		}
	}
	return count >= 4
}

func (s *session) enqueueQuestion(q *question) bool {
	if len(s.ai.queue) > 0 {
		// Give earlier arrivals the first available slots before recording
		// whether this request has to wait.
		s.startQuestions()
	}
	outstanding := len(s.ai.active) + len(s.ai.queue)
	waiting := outstanding >= maxActiveQuestions
	if outstanding >= maxActiveQuestions+12 {
		if q.page == nil {
			s.indexDeclinedMention(q)
		}
		s.statusNotice(q, "queue_full")
		s.activity(q, "busy", "Skipped because all 12 queue slots are occupied", state.Event{Level: "WARN", Outcome: "busy"})
		return false
	}
	if s.hostQueueFull(q) {
		s.indexDeclinedMention(q)
		s.activity(q, "busy", "Too many outstanding requests from one host", state.Event{Outcome: "host_queue_limit"})
		return false
	}
	if err := s.billNewQuestion(q); err != nil {
		if err == state.ErrDailyRequestLimit {
			s.indexDeclinedMention(q)
			s.activity(q, "skipped", "Daily public request limit reached", state.Event{Outcome: "daily_request_limit"})
			return false
		}
		s.activity(q, "failure", "Could not start spending ledger for this request", state.Event{Level: "ERROR", Outcome: "ledger_unavailable"})
		s.statusNotice(q, "ledger_unavailable")
		return false
	}
	q.request.Metered = true
	timeout := v1.RequestTimeout
	if s.g.toolRequests != nil {
		d, err := s.g.DB.ModelDefault()
		if err != nil {
			s.statusNotice(q, "settings_unavailable")
			s.activity(q, "failure", "Could not read model settings", state.Event{Outcome: "storage_unavailable"})
			return false
		}
		q.request.ModelDefault = &d
		r, err := s.g.DB.Role(q.mask)
		if err != nil {
			return false
		}
		q.request.OwnerBudget = r == "owner"
		if q.request.OwnerBudget {
			timeout = v1.OwnerRequestTimeout
		}
	}
	q.ctx, q.stop = context.WithDeadline(s.ai.ctx, q.started.Add(timeout))
	deadline, _ := q.ctx.Deadline()
	q.request.Deadline = deadline.UnixMilli()
	q.request.Tools = s.g.toolRequests != nil
	if waiting {
		s.activity(q, "queued", "Waiting for a worker slot", state.Event{Detail: fmt.Sprintf("%d other questions waiting", outstanding-maxActiveQuestions), Outcome: "queued"})
	}
	q.membersAtAsk = maps.Clone(s.members[q.key])
	s.ai.queue = append(s.ai.queue, q)
	return true
}

func (s *session) indexDeclinedMention(q *question) {
	if err := s.g.DB.RecordDeclinedMention(q.request.ID, q.key, q.request.Ask.MessageID, q.started); err != nil {
		s.activity(q, "context_warning", "Could not index declined mention", state.Event{Outcome: "storage_unavailable"})
	}
}

func mentionGrants(text string, grants toolspec.Grants) toolspec.Grants {
	for line := range strings.SplitSeq(text, "\n") {
		if !control.WithheldJoinParameters(line) {
			continue
		}
		// Redacted qualifiers cannot authorize a change. Retain the tools
		// that can answer about the visible portion of the conversation.
		grants = toolspec.ReviewGrants(grants)
		for name := range grants {
			if d, ok := toolspec.Find(name); !ok || d.Mutation {
				delete(grants, name)
			}
		}
		break
	}
	return grants
}
