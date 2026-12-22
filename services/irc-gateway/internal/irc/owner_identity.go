package irc

import (
	"strings"
	"time"

	"github.com/lrstanley/girc"
	"lolo.local/irc-gateway/internal/addressing"
)

// Account evidence supplements the stored owner mask. It never grants a role
// to another mask and is never cached for a future mention.
func (s *session) ownerAccount(nick, account string) bool {
	want := s.g.Config.OwnerAccount
	if want == "" {
		want = nick
	}
	return account != "" && account != "*" && s.fold(account) == s.fold(want)
}

type ownerCheck struct {
	mask     string
	room     *channelInfo
	messages []ownerLine
}

type ownerLine struct {
	event   *girc.Event
	arrived time.Time
}

// Do not dispatch a command while a possible correction awaits verification.
func (s *session) waitingForOwner(q *question) bool {
	if !q.ownerVerified {
		return false
	}
	p := s.whois[s.fold(q.nick)]
	return p != nil && p.owner != nil && p.owner.room == q.room && p.owner.mask == q.mask
}

// Called only for a live channel message from the exact stored owner mask.
// Networks and bouncers without usable account tags need a fresh server reply.
func (s *session) ownerMessage(e *girc.Event, mask string) bool {
	nick, key := e.Source.Name, s.fold(e.Source.Name)
	if stamp, ok := e.Tags["time"]; ok {
		at, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil || at.Before(s.started) || at.After(time.Now().Add(90*time.Second)) {
			return false
		}
	}
	account, supplied := e.Tags["account"]
	if supplied || s.enabled["account-tag"] && s.g.Config.Bouncer == nil {
		if !s.enabled["account-tag"] || !s.ownerAccount(nick, account) {
			s.invalidateOwner(key)
			return false
		}
		if p := s.whois[key]; p == nil || p.owner == nil {
			return true
		}
	}
	if s.ai == nil || strings.HasPrefix(e.Last(), "!") {
		return false
	}
	room := s.info[s.fold(e.Params[0])]
	if room == nil {
		return false
	}
	line := ownerLine{event: e, arrived: time.Now()}
	if p := s.whois[key]; p != nil {
		if check := p.owner; !p.abandoned && check != nil && check.mask == mask && check.room == room {
			if len(check.messages) >= 12 {
				s.invalidateOwner(key)
			} else {
				check.messages = append(check.messages, line)
			}
		} else if s.collectingMention(room, mask, line.arrived) != nil {
			s.invalidateOwner(key)
		}
		return false
	}
	// Avoid generating WHOIS traffic for ordinary chat. Unverified messages
	// cannot serve as the owner's previous instructions or follow-ups.
	if !addressing.Mention(girc.StripRaw(e.Last()), s.nick, s.mapping) && s.collectingMention(room, mask, time.Now()) == nil {
		return false
	}
	s.whois[key] = &whoisPending{nick: nick, until: time.Now().Add(6 * time.Second), fields: map[string]any{},
		owner: &ownerCheck{mask: mask, room: room, messages: []ownerLine{line}}}
	s.w.send("WHOIS " + nick)
	return false
}

func (s *session) finishOwnerCheck(p *whoisPending) {
	check := p.owner
	key := s.fold(p.nick)
	account := p.account
	if account == "" && p.identifiedNick {
		account = key // Rizon 307, never a generic registered-nick indicator.
	}
	role, err := s.g.DB.Role(check.mask)
	live, ok := s.resolve(p.nick)
	if err != nil || role != "owner" || !ok || live != check.mask || !p.seen || p.mask != check.mask ||
		!s.ownerAccount(p.nick, account) || !time.Now().Before(p.until) {
		s.invalidateOwner(key)
		return
	}
	for _, line := range check.messages {
		e := line.event
		channel := e.Params[0]
		if s.info[s.fold(channel)] != check.room || s.members[s.fold(channel)][key] != check.mask {
			return
		}
		s.chat(channel, e.Source.Name, check.mask, e, role, line.arrived)
	}
}

func (s *session) observeOwnerIdentity(e *girc.Event) {
	if e.Source == nil {
		return
	}
	key := s.fold(e.Source.Name)
	switch e.Command {
	case "ACCOUNT":
		if !s.ownerAccount(e.Source.Name, e.Last()) {
			s.invalidateOwner(key)
		}
	case "QUIT", "NICK", "CHGHOST":
		s.invalidateOwner(key)
	case "PART", "KICK":
		if e.Command == "KICK" && len(e.Params) >= 2 {
			key = s.fold(e.Params[1])
		}
		if p := s.whois[key]; p != nil && p.owner != nil && len(e.Params) > 0 && p.owner.room == s.info[s.fold(e.Params[0])] {
			s.abandonOwnerCheck(p)
		}
	}
}

func (s *session) abandonOwnerCheck(p *whoisPending) {
	p.abandoned, p.owner, p.until = true, nil, time.Now().Add(15*time.Second)
}

// Remove the queued work as well as cancelling in-flight worker and host calls.
func (s *session) invalidateOwner(key string) {
	if p := s.whois[key]; p != nil && p.owner != nil {
		s.abandonOwnerCheck(p)
	}
	if s.ai == nil {
		return
	}
	const reason = "Owner identity is no longer verified"
	kept := s.ai.queue[:0]
	for _, q := range s.ai.queue {
		if q.ownerVerified && s.fold(q.nick) == key {
			s.cancelActivity(q, reason)
		} else {
			kept = append(kept, q)
		}
	}
	clear(s.ai.queue[len(kept):])
	s.ai.queue = kept
	for id, q := range s.ai.active {
		if q.ownerVerified && s.fold(q.nick) == key {
			s.cancelActivity(q, reason)
			delete(s.ai.active, id)
		}
	}
}
