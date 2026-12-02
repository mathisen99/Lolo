package irc

import (
	"fmt"
	"strings"
	"time"

	"github.com/lrstanley/girc"

	"lolo.local/irc-gateway/internal/addressing"
	"lolo.local/irc-gateway/internal/conversation"
	"lolo.local/irc-gateway/internal/numerics"
	"lolo.local/irc-gateway/internal/state"
)

type channelInfo struct {
	history                   *conversation.History
	namesComplete             bool
	names                     map[string]string
	echoes                    []echoLine
	topic, topicSetter, modes string
}

func (s *session) logChannel(ch, level, name, summary string) {
	s.g.Journal.Emit(state.Event{
		Level: level, Component: "irc", Connection: s.id,
		Channel: ch, Name: name, Summary: summary,
	})
}

func (s *session) who(ch, ident, host, nick string) {
	members := s.members[s.fold(ch)]
	n := s.fold(nick)
	if _, present := members[n]; !present {
		return
	}
	if mask, ok := addressing.Mask(nick+"!"+ident+"@"+host, s.mapping); ok {
		members[n] = mask
	}
}
func (s *session) roster(e *girc.Event) error {
	p := e.Params
	if len(p) == 0 && e.Command != "QUIT" {
		return nil
	}
	nick := ""
	if e.Source != nil {
		nick = s.fold(e.Source.Name)
	}
	self := s.fold(s.nick)
	key := ""
	if len(p) > 0 {
		key = s.fold(p[0])
	}
	switch e.Command {
	case "005":
		for _, option := range p[1:] {
			k, v, ok := strings.Cut(option, "=")
			if option == "WHOX" {
				s.whoX = true
			}
			if !ok {
				continue
			}
			switch k {
			case "CASEMAPPING":
				switch v {
				case "ascii", "strict-rfc1459", "rfc1459":
					s.mapping = v
					if err := s.g.DB.SetCaseMapping(v); err != nil {
						return err
					}
				}
			case "NETWORK":
				s.networkName = v
			case "PREFIX":
				if _, symbols, ok := strings.Cut(v, ")"); ok {
					s.prefix = symbols
				}
			}
		}
	case "JOIN":
		if !addressing.Channel(p[0]) {
			return nil
		}
		if nick == self {
			s.members[key] = map[string]string{}
			s.info[key] = &channelInfo{}
			s.logChannel(p[0], "INFO", "channel.joined", "Joined "+p[0])
			if s.marketEnabled(key) {
				s.logChannel(p[0], "INFO", "market.ready", "Listening for the pinned market bulletin source")
			}
			if !s.channelResult(p[0], true, true, "Joined "+p[0]+".") {
				return nil
			}
			if s.whoX {
				s.w.send("WHO " + p[0] + " %tcuhn,42")
			} else {
				s.w.send("WHO " + p[0])
			}
			s.w.send("MODE " + p[0])
		}
		s.display(p[0], e.Source.Name)
		if members := s.members[key]; members != nil {
			if m, ok := s.mask(e); ok {
				members[nick] = m
				if nick != self {
					if err := s.g.DB.ReminderJoined(key, nick, m); err != nil {
						s.logChannel(p[0], "ERROR", "reminder.join", "Could not record a recipient joining")
					}
				}
			}
		}
	case "353":
		if len(p) >= 4 {
			if members := s.members[s.fold(p[2])]; members != nil {
				for _, token := range strings.Fields(e.Last()) {
					raw := strings.TrimLeft(token, s.prefix)
					n, _, _ := strings.Cut(raw, "!")
					s.display(p[2], n)
					if m, ok := addressing.Mask(raw, s.mapping); ok {
						members[s.fold(n)] = m
					} else if _, known := members[s.fold(n)]; !known {
						members[s.fold(n)] = ""
					}
				}
			}
		}
	case "366":
		if len(p) > 1 {
			if c := s.info[s.fold(p[1])]; c != nil {
				c.namesComplete = true
			}
		}
	case "331", "332", "333", "324":
		if len(p) > 1 {
			if c := s.info[s.fold(p[1])]; c != nil {
				switch e.Command {
				case "331":
					c.topic = ""
				case "332":
					if len(p) > 2 {
						c.topic = p[2]
					}
				case "333":
					if len(p) > 2 {
						c.topicSetter = p[2]
					}
				case "324":
					if len(p) > 2 {
						c.modes = p[2]
					}
				}
			}
		}
	case "TOPIC":
		if c := s.info[key]; c != nil && len(p) > 1 {
			c.topic = p[1]
			c.topicSetter = nick
		}
	case "MODE":
		if s.info[key] != nil {
			s.w.send("MODE " + p[0])
		}
	case "354":
		if len(p) == 6 && p[1] == "42" {
			s.who(p[2], p[3], p[4], p[5])
		}
	case "352":
		if len(p) >= 7 {
			s.who(p[1], p[2], p[3], p[5])
		}
	case "PART":
		if nick == self {
			delete(s.members, key)
			delete(s.info, key)
			s.logChannel(p[0], "INFO", "channel.parted", "Left "+p[0])
			s.channelResult(p[0], false, true, "Left "+p[0]+".")
		} else {
			delete(s.members[key], nick)
			if room := s.info[key]; room != nil {
				delete(room.names, nick)
			}
		}
	case "KICK":
		if len(p) < 2 {
			return nil
		}
		if s.fold(p[1]) == self {
			delete(s.members, key)
			delete(s.info, key)
			s.logChannel(p[0], "WARN", "channel.kicked", "Kicked from "+p[0])
			s.channelReceipts(s.pending[key].waiters, "kicked", p[0])
			delete(s.pending, key)
			return s.g.DB.Suspend(key)
		}
		delete(s.members[key], s.fold(p[1]))
		if room := s.info[key]; room != nil {
			delete(room.names, s.fold(p[1]))
		}
	case "QUIT", "NICK", "CHGHOST":
		for ch, members := range s.members {
			if _, ok := members[nick]; !ok {
				continue
			}
			delete(members, nick)
			if room := s.info[ch]; room != nil {
				delete(room.names, nick)
			}
			if e.Command == "NICK" {
				m, _ := addressing.Mask(p[0]+"!"+e.Source.Ident+"@"+e.Source.Host, s.mapping)
				members[s.fold(p[0])] = m
				s.display(ch, p[0])
			}
			if e.Command == "CHGHOST" && len(p) == 2 {
				s.display(ch, e.Source.Name)
				m, _ := addressing.Mask(e.Source.Name+"!"+p[0]+"@"+p[1], s.mapping)
				members[nick] = m
			}
		}
		if e.Command == "NICK" && nick == self {
			s.nick = p[0]
			s.scheduleNickRecovery()
		} else if nick == s.fold(s.g.Config.Nick) && (e.Command == "QUIT" || e.Command == "NICK" && s.fold(p[0]) != nick) {
			s.tryPreferredNick(time.Now())
		}
	case "403", "405", "437", "442", "471", "473", "474", "475", "476", "477", "479", "489":
		if len(p) > 1 {
			d, _ := numerics.Lookup(e.Command)
			if req, ok := s.pending[s.fold(p[1])]; ok {
				s.channelResult(p[1], req.sent, false, fmt.Sprintf("%s · %s", e.Command, d.Summary()))
			}
		}
	}
	return nil
}
