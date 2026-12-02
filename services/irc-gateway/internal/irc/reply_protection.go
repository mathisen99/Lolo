package irc

import (
	"fmt"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
	"time"
)

// Trip silently, including cancelling replies already queued for that audience.
func (s *session) allowMention(channel, nick, mask, room, msg string, now time.Time) bool {
	decision, err := s.g.DB.AdmitMention(mask, room, msg, now)
	if err != nil {
		s.skipped(channel, nick, "Reply protection unavailable")
		return false
	}
	if decision.Allowed {
		return true
	}
	if decision.Tripped {
		summary := "Automatic reply pause · " + decision.Reason
		if decision.Pairs > 0 {
			summary += fmt.Sprintf(" · %d follow-ups in %s", decision.Pairs, decision.Span.Round(time.Second))
		}
		s.skipped(channel, nick, summary)
		matches := func(q *question) bool {
			if decision.Room {
				return q.key == room
			}
			return q.mask == mask || q.recipientMask == mask
		}
		kept := s.ai.queue[:0]
		for _, q := range s.ai.queue {
			if matches(q) {
				s.cancelActivity(q, "Reply protection stopped queued work")
			} else {
				kept = append(kept, q)
			}
		}
		clear(s.ai.queue[len(kept):])
		s.ai.queue = kept
		for key, q := range s.ai.active {
			if matches(q) {
				s.cancelActivity(q, "Reply protection stopped active work")
				delete(s.ai.active, key)
			}
		}
	}
	return false
}
func (s *session) recordDelivery(q *question, mask string) {
	if err := s.g.DB.DeliveredTo(mask, q.key, q.request.ID, time.Now()); err != nil {
		s.g.log(s.id, "ERROR", "reply_protection.delivery", "Could not record a reply for loop detection")
	}
}
func (s *session) replyProtection(q *question, a map[string]string) v1.ToolResult {
	switch a["action"] {
	case "list":
		if a["nick"] != "" {
			break
		}
		pauses, err := s.g.DB.ReplyPauses(q.mask, time.Now())
		if err != nil {
			return actionError(err)
		}
		return v1.ToolResult{Status: "ok", Count: len(pauses), Data: pauses}
	case "clear":
		if a["nick"] == "" {
			break
		}
		_, mask := s.preferenceTarget(q, a["nick"])
		if mask == "" {
			return v1.ToolResult{Status: "identity_unavailable"}
		}
		if err := s.g.DB.ClearReplyPause(state.Actor{Mask: q.mask, Connection: s.id}, mask); err != nil {
			return actionError(err)
		}
		return v1.ToolResult{Status: "ok", Data: a["nick"]}
	}
	return v1.ToolResult{Status: "invalid_arguments"}
}
