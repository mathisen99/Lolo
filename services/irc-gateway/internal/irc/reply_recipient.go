package irc

import (
	"slices"
	"time"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/modelpolicy"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/addressing"
	"lolo.local/irc-gateway/internal/state"
)

// Provide only peers named by the speaker whose identity still matches the
// roster at dispatch. The router decides which role each person plays.
func (s *session) mentionedMembers(q *question) []string {
	var peers []string
	for _, key := range addressing.NickWords(q.request.Ask.Text, s.mapping) {
		mask := q.membersAtAsk[key]
		if mask == "" || key == s.fold(q.nick) || key == s.fold(s.nick) || s.members[q.key][key] != mask {
			continue
		}
		nick := s.displayName(q.key, key)
		if !slices.Contains(peers, nick) && s.recipientAllowed(q, mask) {
			peers = append(peers, nick)
		}
	}
	return peers
}

// Only the public address changes. All tool grants, billing and grants for
// model use continue to belong to the identity on the original question.
func (s *session) selectRecipient(q *question, plan *modelpolicy.Plan, nick string) {
	key := s.fold(nick)
	if key == s.fold(q.nick) {
		return
	}
	mask := q.membersAtAsk[key]
	if girc.IsValidNick(nick) && key != s.fold(s.nick) && mask != "" && s.members[q.key][key] == mask {
		grounded := addressing.Mention(q.request.Ask.Text, nick, s.mapping)
		if !grounded {
			person := s.g.DB.MemoryPerson(q.key, mask)
			for _, l := range v1.MergeLines(q.request.History, q.recalled) {
				if s.fold(l.Speaker) == key && l.Person == person {
					grounded = true
					break
				}
			}
		}
		if grounded && s.recipientAllowed(q, mask) {
			prefs, err := s.g.DB.ReplyPreferences(q.ctx, mask)
			if err == nil {
				plan.ReplyTo = s.displayName(q.key, key)
				plan.RecipientPreferences = prefs
				q.request.Facts.ReplyTo, q.recipientMask = plan.ReplyTo, mask
				s.activity(q, "reply_recipient", "Addressing the channel reply to "+plan.ReplyTo, state.Event{Outcome: "selected"})
				return
			}
		}
	}
	s.activity(q, "reply_recipient", "Requested reply recipient unavailable", state.Event{Outcome: "unavailable"})
	plan.RecipientUnresolved = true
	if q.request.ChannelContext && q.request.ToolAccess != nil && q.request.ToolAccess.Has(toolspec.AddressReply.Name, "") {
		plan.Notice = "The intended recipient is unresolved. Use available conversation evidence to resolve the recipient by their original message if possible. If it remains unclear, ask the current speaker without pinging anyone else."
		return
	}
	plan.Notice = "Address the asker. You could not verify a single eligible intended recipient in this channel. Ask them to clarify who to address, without pinging anyone else or claiming delivery."
}

func (s *session) recipientAllowed(q *question, mask string) bool {
	paused, err := s.g.DB.ReplyPaused(mask, q.key, time.Now())
	return err == nil && !paused
}

func (s *session) recipientCurrent(q *question) bool {
	return s.members[q.key][s.fold(q.request.Facts.ReplyTo)] == q.recipientMask &&
		s.recipientAllowed(q, q.recipientMask)
}

func (s *session) addressReply(q *question, id string) v1.ToolResult {
	if q.models == nil || !q.models.plan.RecipientUnresolved || q.page != nil {
		return v1.ToolResult{Status: "recipient_already_decided"}
	}
	if nick := s.messageAuthor(q, id); nick != "" {
		plan := &q.models.plan
		s.selectRecipient(q, plan, nick)
		if plan.ReplyTo != "" {
			plan.RecipientUnresolved = false
			return v1.ToolResult{Status: "ok", Data: map[string]any{"reply_to": plan.ReplyTo, "reply_preferences": plan.RecipientPreferences}}
		}
	}
	return v1.ToolResult{Status: "recipient_unavailable"}
}

func (s *session) messageAuthor(q *question, id string) string {
	for _, line := range v1.MergeLines(q.request.History, q.recalled) {
		if id == "" || line.MessageID != id || line.Person == "" || line.Person == "bot" {
			continue
		}
		if mask := q.membersAtAsk[s.fold(line.Speaker)]; mask == "" || s.g.DB.MemoryPerson(q.key, mask) != line.Person {
			return ""
		}

		return line.Speaker
	}
	return ""
}
