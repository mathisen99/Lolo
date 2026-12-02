package irc

import (
	"lolo.local/irc-gateway/internal/conversation"
	"lolo.local/irc-gateway/internal/state"
	"slices"
	"time"
)

// On a fresh IRC session, recover a bounded slice of the same room's eligible
// public conversation.
func (s *session) recentHistory(room, msg string, now, stamp time.Time) *conversation.History {
	h := conversation.New()
	until := now
	if stamp.Before(until) {
		until = stamp
	}
	page, err := s.g.DB.Recall(s.ai.ctx, state.MemoryQuery{Room: room, Limit: conversation.RecentLines, From: now.Add(-conversation.RecentWindow), Until: until, Exclude: msg})
	if err != nil {
		s.g.log(s.id, "WARN", "memory.context", "Recent channel context unavailable")
		return h
	}
	for _, line := range slices.Backward(page.Matches) {
		at, err := time.Parse(time.RFC3339Nano, line.Time)
		if err != nil {
			continue
		}
		h.Add(at, line)
	}
	return h
}
