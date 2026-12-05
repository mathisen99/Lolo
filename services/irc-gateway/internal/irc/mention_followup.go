package irc

import (
	"encoding/json"
	"slices"
	"time"

	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

const (
	defaultMentionWait  = 1500 * time.Millisecond
	maxMentionWait      = 5 * time.Second
	maxMentionJSONBytes = 8 << 10
)

// The session loop owns the queue and the collection deadlines. A busy
// worker can delay dispatch, but cannot extend the window for appending chat.
func (s *session) collectingMention(room *channelInfo, mask string, now time.Time) *question {
	for _, q := range s.ai.queue {
		if q.room == room && q.mask == mask && now.Before(q.collectUntil) {
			return q
		}
	}
	return nil
}

func (q *question) acceptsFollowup(line v1.Line, reply string) bool {
	if reply != "" {
		// Native replies carry their own conversation link, even when the
		// gateway has no local copy of the message they address.
		return reply == q.request.Ask.MessageID || reply == q.request.Ask.ReplyTo || q.followupIDs[reply]
	}
	return line.AddressedTo == ""
}

func (s *session) appendFollowup(q *question, line v1.Line, serverID string, masks map[string]string, now time.Time) {
	text := q.request.Ask.Text + "\n" + line.Text
	encoded, _ := json.Marshal(text)
	if len(encoded) > maxMentionJSONBytes {
		// A correction can change the intent. Never act on a truncated request.
		s.activity(q, "failure", failureSummary("question_too_long"), state.Event{Level: "WARN", Outcome: "question_too_long"})
		s.statusNotice(q, "question_too_long")
		q.stop()
		s.ai.queue = slices.DeleteFunc(s.ai.queue, func(other *question) bool { return other == q })
		return
	}
	q.request.Ask.Text = text
	if serverID != "" {
		if q.followupIDs == nil {
			q.followupIDs = make(map[string]bool)
		}
		q.followupIDs[serverID] = true
	}
	for nick, mask := range masks {
		if q.explicitMasks == nil {
			q.explicitMasks = make(map[string]string)
		}
		if old, seen := q.explicitMasks[nick]; seen && old != mask {
			mask = ""
		}
		q.explicitMasks[nick] = mask
	}
	q.collectUntil = now.Add(s.g.Config.MentionWait)
	if limit := q.started.Add(maxMentionWait); q.collectUntil.After(limit) {
		q.collectUntil = limit
	}
}
