package irc

import (
	"github.com/lrstanley/girc"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/addressing"
	"strings"
	"time"
)

type whoisPending struct {
	owner          *ownerCheck
	tradeArgs      map[string]string
	mask, account  string
	identifiedNick bool
	job            toolJob
	nick           string
	fields         map[string]any
	until          time.Time
	seen           bool
	abandoned      bool
}

func (s *session) whoisAllowed(q *question, nick string) bool {
	role, err := s.g.DB.Role(q.mask)
	if err != nil || role == "ignored" {
		return false
	}
	_, present := s.members[q.key][s.fold(nick)]
	return present || role == "owner" || role == "admin"
}
func (s *session) startWhois(j toolJob, nick string) {
	if !girc.IsValidNick(nick) || len(nick) > 64 || strings.ContainsAny(nick, "?*, :\r\n\x00") {
		s.toolDone(j, v1.ToolResult{Status: "invalid_nick"})
		return
	}
	if !s.whoisAllowed(j.q, nick) {
		s.toolDone(j, v1.ToolResult{Status: "not_permitted"})
		return
	}
	k := s.fold(nick)
	if s.whois[k] != nil {
		s.toolDone(j, v1.ToolResult{Status: "lookup_pending"})
		return
	}
	s.whois[k] = &whoisPending{job: j, nick: nick, fields: map[string]any{"nick": nick}, until: time.Now().Add(6 * time.Second)}
	s.w.send("WHOIS " + nick)
}

// A wallet lookup shares the per-nick WHOIS slot with ordinary WHOIS tools.
func (s *session) tradeWhois(j toolJob, args map[string]string) {
	nick := j.subject().nick
	k := s.fold(nick)
	if s.whois[k] != nil {
		s.toolDone(j, v1.ToolResult{Status: "lookup_pending"})
		return
	}
	s.whois[k] = &whoisPending{job: j, nick: nick, tradeArgs: args, fields: map[string]any{}, until: time.Now().Add(6 * time.Second)}
	s.w.send("WHOIS " + nick)
}
func (s *session) whoisFailure(p *whoisPending, status string) {
	if p.tradeArgs != nil {
		status = "game_identity_unavailable"
	}
	s.toolDone(p.job, v1.ToolResult{Status: status})
}
func (s *session) whoisNumeric(e *girc.Event) {
	if len(e.Params) < 2 || e.Source == nil || !e.Source.IsServer() || s.fold(e.Params[0]) != s.fold(s.nick) {
		return
	}
	key := s.fold(e.Params[1])
	p := s.whois[key]
	if p == nil {
		return
	}
	if p.abandoned {
		if e.Command == "318" {
			delete(s.whois, key)
		}
		return
	}
	switch e.Command {
	case "311":
		if p.owner != nil && (p.seen || len(e.Params) < 6) {
			s.invalidateOwner(key)
			return
		}
		if len(e.Params) >= 6 {
			p.mask, _ = addressing.Mask(e.Params[1]+"!"+e.Params[2]+"@"+e.Params[3], s.mapping)
			p.seen = true
			p.fields["nick"] = e.Params[1]
			p.fields["real_name"] = s.g.Trace.ChatText(e.Last())
		}
	case "307":
		// Rizon identifies an authenticated holder of this registered nickname with 307.
		p.identifiedNick = s.g.DB.Network == "irc.rizon.net"
	case "330":
		if p.owner != nil && (p.account != "" || len(e.Params) < 3 || !s.ownerAccount(p.nick, e.Params[2])) {
			s.invalidateOwner(key)
			return
		}
		if len(e.Params) >= 3 {
			p.account = s.fold(e.Params[2])
			p.fields["account"] = s.g.Trace.ChatText(e.Params[2])
		}
	case "301":
		p.fields["away"] = true
	case "671":
		p.fields["secure_connection"] = true
	case "313":
		p.fields["network_operator"] = true
	case "401":
		if p.owner != nil {
			s.invalidateOwner(key)
			return
		}
		s.whoisFailure(p, "offline")
		p.abandoned = true
		p.until = time.Now().Add(15 * time.Second)
	case "318":
		if p.owner != nil {
			s.finishOwnerCheck(p)
			delete(s.whois, key)
			s.startQuestions()
			return
		}
		delete(s.whois, key)
		if p.tradeArgs != nil {
			live, _ := s.resolve(p.nick)
			if !p.seen || p.mask != p.job.subject().mask || live != p.mask || p.account == "*" {
				s.whoisFailure(p, "unavailable")
				return
			}
			if p.account == "" && p.identifiedNick {
				p.account = key
			}
			s.tradeForPlayer(p.job, p.tradeArgs, p.account, false)
			return
		}
		if !s.whoisAllowed(p.job.q, p.nick) {
			s.toolDone(p.job, v1.ToolResult{Status: "not_permitted"})
			return
		}
		if !p.seen {
			s.toolDone(p.job, v1.ToolResult{Status: "unavailable"})
			return
		}
		s.toolDone(p.job, v1.ToolResult{Status: "ok", Count: 1, Data: p.fields})
	}
}
func (s *session) expireWhois(now time.Time) {
	for key, p := range s.whois {
		if p.abandoned {
			if now.After(p.until) {
				delete(s.whois, key)
			}
			continue
		}
		if p.owner != nil {
			if !now.Before(p.until) {
				s.invalidateOwner(key)
			}
			continue
		}
		if now.Before(p.until) && p.job.ctx.Err() == nil && p.job.q.ctx.Err() == nil {
			continue
		}
		s.whoisFailure(p, "timeout")
		p.abandoned = true
		p.until = now.Add(15 * time.Second)
	}
}
