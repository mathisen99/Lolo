package irc

import (
	"github.com/lrstanley/girc"
	v1 "lolo.local/contracts/v1"
	"strings"
	"time"
)

type whoisPending struct {
	job       toolJob
	nick      string
	fields    map[string]any
	until     time.Time
	seen      bool
	abandoned bool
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
func (s *session) whoisNumeric(e *girc.Event) {
	if len(e.Params) < 2 {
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
		if len(e.Params) >= 6 {
			p.seen = true
			p.fields["nick"] = e.Params[1]
			p.fields["real_name"] = s.g.Trace.ChatText(e.Last())
		}
	case "330":
		if len(e.Params) >= 3 {
			p.fields["account"] = s.g.Trace.ChatText(e.Params[2])
		}
	case "301":
		p.fields["away"] = true
	case "671":
		p.fields["secure_connection"] = true
	case "313":
		p.fields["network_operator"] = true
	case "401":
		s.toolDone(p.job, v1.ToolResult{Status: "offline"})
		p.abandoned = true
		p.until = time.Now().Add(15 * time.Second)
	case "318":
		delete(s.whois, key)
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
		if now.Before(p.until) && p.job.ctx.Err() == nil && p.job.q.ctx.Err() == nil {
			continue
		}
		s.toolDone(p.job, v1.ToolResult{Status: "timeout"})
		p.abandoned = true
		p.until = now.Add(15 * time.Second)
	}
}
