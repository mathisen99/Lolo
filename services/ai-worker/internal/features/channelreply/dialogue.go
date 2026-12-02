package channelreply

import (
	"strings"
	"time"

	v1 "lolo.local/contracts/v1"
)

type DialogueLine struct {
	MessageID string `json:"message_id,omitempty"`
	ReplyTo   string `json:"reply_to,omitempty"`
	Time      string `json:"time,omitempty"`
	Source    string `json:"source"`
	Speaker   string `json:"speaker"`
	To        string `json:"to,omitempty"`
	Text      string `json:"text"`
}

// RecentDialogue uses the gateway-selected history in chronological order. In
// private action checks, a bot reply must be linked to the verified asker's
// message and addressed back to them. Display names alone cannot bind a turn.
func RecentDialogue(q v1.Request, includeChannel bool) []DialogueLine {
	askedAt, _ := time.Parse(time.RFC3339Nano, q.Ask.Time)
	parents := map[string]bool{}
	for _, l := range q.History {
		if q.Ask.Person != "" && l.Person == q.Ask.Person && l.MessageID != "" && l.MessageID != q.Ask.MessageID {
			parents[l.MessageID] = true
		}
	}
	var lines []DialogueLine
	var focused []int
	parent := -1
	for _, l := range q.History {
		if l.Text == "" || (q.Ask.MessageID != "" && l.MessageID == q.Ask.MessageID) {
			continue
		}
		if !askedAt.IsZero() {
			if at, err := time.Parse(time.RFC3339Nano, l.Time); err == nil && at.After(askedAt) {
				continue
			}
		}
		source := "channel"
		switch {
		case q.Ask.Person != "" && l.Person == q.Ask.Person:
			source = "asker"
		case l.Person == "bot" && parents[l.ReplyTo] && strings.EqualFold(l.AddressedTo, q.Ask.Speaker):
			source = "bot_reply_to_asker"
		case !includeChannel:
			continue
		case l.Person == "bot":
			source = "bot"
		}
		if source == "asker" || source == "bot_reply_to_asker" {
			focused = append(focused, len(lines))
		}
		if q.Ask.ReplyTo != "" && q.Ask.ReplyTo == l.MessageID {
			parent = len(lines)
		}
		body := l.Text
		if includeChannel && !q.ChannelContext {
			r := []rune(body)
			if len(r) > 240 {
				body = string(r[:240]) + "…"
			}
		}
		lines = append(lines, DialogueLine{MessageID: l.MessageID, ReplyTo: l.ReplyTo, Time: l.Time, Source: source, Speaker: l.Speaker, To: l.AddressedTo, Text: body})
	}
	// The gateway has already bounded the opening channel snapshot. Keep all speakers and full references for routing.
	if includeChannel && q.ChannelContext || len(lines) <= 6 {
		return lines
	}
	keep := map[int]bool{}
	if parent >= 0 {
		keep[parent] = true
	}
	for _, i := range focused[max(0, len(focused)-4):] {
		keep[i] = true
	}
	for i := len(lines) - 1; len(keep) < 6; i-- {
		keep[i] = true
	}
	out := make([]DialogueLine, 0, 6)
	for i, line := range lines {
		if keep[i] {
			out = append(out, line)
		}
	}
	return out
}
