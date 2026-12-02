package irc

import (
	"github.com/lrstanley/girc"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
	"sort"
	"strings"
	"time"
)

func (s *session) display(ch, nick string) {
	if r := s.info[s.fold(ch)]; r != nil {
		if r.names == nil {
			r.names = make(map[string]string)
		}
		r.names[s.fold(nick)] = nick
	}
}
func (s *session) displayName(ch, key string) string {
	if r := s.info[ch]; r != nil && r.names[key] != "" {
		return r.names[key]
	}
	return key
}
func (s *session) network() string {
	if s.networkName != "" {
		return s.networkName
	}
	return s.g.DB.Network
}

func (s *session) remember(room, nickKey, server string, at time.Time, l v1.Line, sources ...string) bool {
	if err := s.g.DB.Remember(room, nickKey, server, at, l, sources...); err != nil {
		s.g.log(s.id, "ERROR", "memory.write", "Could not save a channel message")
		return false
	}
	return true
}
func (s *session) includeParent(q *question) {
	id := q.request.Ask.ReplyTo
	for depth := 0; id != "" && depth < 2; depth++ {
		var parent v1.Line
		for i, line := range q.request.History {
			if line.MessageID == id {
				parent = line
				q.request.History[i].Priority = 1000 - depth
				break
			}
		}
		if parent.MessageID == "" {
			var found bool
			parent, found = s.g.DB.Parent(q.key, id)
			if !found {
				break
			}
			parent.Priority = 1000 - depth
			q.request.History = append(q.request.History, parent)
		}
		id = parent.ReplyTo
	}
	if q.request.Ask.ReplyTo != "" {
		sort.SliceStable(q.request.History, func(i, j int) bool {
			a, _ := time.Parse(time.RFC3339Nano, q.request.History[i].Time)
			b, _ := time.Parse(time.RFC3339Nano, q.request.History[j].Time)
			return a.Before(b)
		})
	}
}

type echoLine struct {
	request string
	wire    string
	at      time.Time
	line    v1.Line
}

func (s *session) outgoingMemory(q *question, body string, now time.Time) v1.Line {
	nick := q.request.ReplyNick()
	var recipient string
	if q.recipientMask != "" {
		recipient = s.g.DB.MemoryPerson(q.key, q.recipientMask)
	}
	return v1.Line{RecipientPerson: recipient, Speaker: s.nick, Person: "bot", MessageID: q.outboundID, ReplyTo: q.request.Ask.MessageID, AddressedTo: nick, Time: now.UTC().Format(time.RFC3339Nano), Text: s.g.Trace.ChatText(strings.TrimPrefix(body, nick+": "))}
}
func (s *session) expectEcho(q *question) {
	if !s.enabled["echo-message"] {
		return
	}
	now := time.Now()
	pending := q.room.echoes
	for len(pending) > 0 && (len(pending) >= 32 || now.Sub(pending[0].at) > time.Minute) {
		pending = pending[1:]
	}
	q.room.echoes = append(pending, echoLine{q.request.ID, q.lines[0], now, s.outgoingMemory(q, q.lines[0], now)})
}
func (s *session) recordEcho(e *girc.Event) bool {
	if e.Command != "PRIVMSG" || len(e.Params) != 2 || e.Source == nil || s.fold(e.Source.Name) != s.fold(s.nick) {
		return false
	}
	key := s.fold(e.Params[0])
	room := s.info[key]
	if room == nil {
		return true
	}
	for i, p := range room.echoes {
		if p.wire != e.Last() {
			continue
		}
		if time.Since(p.at) < time.Minute {
			s.g.Journal.Emit(state.Event{Component: "ai", Level: "INFO", Connection: s.id, Channel: e.Params[0], Name: "ai.echo", RequestID: p.request, Outcome: "peer_echo", Summary: "IRC peer echoed a reply"})
		}
		room.echoes = append(room.echoes[:i], room.echoes[i+1:]...)
		if p.line.Text != "" && e.Tags["msgid"] != "" && time.Since(p.at) < time.Minute {
			if _, eligible := s.g.DB.Parent(key, p.line.ReplyTo); eligible {
				s.remember(key, s.fold(s.nick), e.Tags["msgid"], p.at, p.line)
			}
		}
		break
	}
	return true
}
