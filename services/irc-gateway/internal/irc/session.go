package irc

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/lrstanley/girc"

	"lolo.local/irc-gateway/internal/addressing"
	"lolo.local/irc-gateway/internal/numerics"
	"lolo.local/irc-gateway/internal/state"
)

type session struct {
	marketFinished            chan marketResult
	marketRunning             int
	sendingTrade              bool
	nextTradeNotice           time.Time
	newsRunning               int
	newsFinished              chan newsResult
	historyPending            []historyRead
	historyFinished           chan historyResult
	historyRunning            bool
	historyWG                 sync.WaitGroup
	readArchive               func(context.Context, state.MemoryQuery) (state.MemoryPage, error)
	feedFinished              chan feedCompletion
	upstream                  upstreamObservation
	sendingReminder           int64
	sendingGame               bool
	registeredAt, lastPong    time.Time
	latency                   time.Duration
	hostFinished              chan hostCompletion
	hostShellSlots            chan struct{}
	hostJobSlot               chan struct{}
	ai                        *aiSession
	started                   time.Time
	historyBatch              map[string]bool
	g                         *Gateway
	w                         *wire
	id, nick, mapping, prefix string
	ready, authed             bool
	collisions                int
	nickRetry                 <-chan time.Time
	lastNickTry               time.Time
	whoX                      bool
	enabled                   map[string]bool
	whois                     map[string]*whoisPending
	networkName               string
	info                      map[string]*channelInfo
	caps                      map[string]string
	members                   map[string]map[string]string
	pending                   map[string]channelRequest
}

func newSession(g *Gateway, w *wire, id string) *session {
	return &session{marketFinished: make(chan marketResult), newsFinished: make(chan newsResult), historyFinished: make(chan historyResult), readArchive: g.DB.Recall, feedFinished: make(chan feedCompletion), hostFinished: make(chan hostCompletion), hostShellSlots: make(chan struct{}, 2), hostJobSlot: make(chan struct{}, 1), enabled: map[string]bool{}, whois: map[string]*whoisPending{}, started: time.Now(), historyBatch: map[string]bool{}, g: g, w: w, id: id, nick: g.Config.Nick, mapping: "rfc1459", prefix: "~&@%+", info: map[string]*channelInfo{}, caps: map[string]string{}, members: map[string]map[string]string{}, pending: map[string]channelRequest{}}
}
func (s *session) fold(v string) string { return addressing.Fold(v, s.mapping) }
func (s *session) mask(e *girc.Event) (string, bool) {
	if e.Source == nil {
		return "", false
	}
	return addressing.Mask(e.Source.Name+"!"+e.Source.Ident+"@"+e.Source.Host, s.mapping)
}
func (s *session) resolve(nick string) (string, bool) {
	key := s.fold(nick)
	found := ""
	for _, members := range s.members {
		mask := members[key]
		if mask != "" {
			if found != "" && found != mask {
				return "", false
			}
			found = mask
		}
	}
	return found, found != ""
}
func (s *session) handle(e *girc.Event) error {
	record := state.Event{Level: "DEBUG", Component: "irc", Connection: s.id, Direction: "in", Name: "wire.receive", Summary: "IRC event received"}
	// Permit protocol labels only. Unparsed lines, trailing text and arbitrary tag values are never diagnostics.
	switch e.Command {
	case "CAP", "AUTHENTICATE", "PING", "PONG", "ERROR", "PRIVMSG", "NOTICE", "JOIN", "PART", "KICK", "NICK", "QUIT", "MODE", "TOPIC", "CHGHOST", "BATCH":
		record.Summary = e.Command + " received"
	}
	if d, ok := numerics.Lookup(e.Command); ok {
		record.Numeric = d.Code
		record.Summary = d.Summary()
		record.Detail = strings.Join(d.Aliases, ", ")
		record.Name = "irc.numeric"
		if strings.HasPrefix(d.Name, "ERR_") {
			record.Level = "WARN"
		}
	}
	channelArg := -1
	switch e.Command {
	case "PRIVMSG", "NOTICE", "JOIN", "PART", "KICK", "MODE", "TOPIC":
		channelArg = 0
	case "315", "324", "329", "331", "332", "333", "352", "366", "403", "405", "442", "471", "473", "474", "475", "476", "477", "479", "489":
		channelArg = 1
	case "353", "354":
		channelArg = 2
	}
	if channelArg >= 0 && len(e.Params) > channelArg && addressing.Channel(e.Params[channelArg]) {
		record.Channel = e.Params[channelArg]
	}
	if (e.Command == "PRIVMSG" || e.Command == "NOTICE") && e.Source != nil && girc.IsValidNick(e.Source.Name) {
		record.Detail = "Sender: " + e.Source.Name
	}
	// Batches may contain history, including old commands. Keep only metadata.
	batch, tagged := e.Tags["batch"]
	historical := tagged && s.historyBatch[batch]
	if e.Command == "BATCH" && len(e.Params) > 0 {
		id := e.Params[0]
		if strings.HasPrefix(id, "+") && len(e.Params) > 1 {
			kind := strings.ToLower(e.Params[1])
			s.historyBatch[id[1:]] = historical || strings.Contains(kind, "history") || strings.Contains(kind, "playback")
		} else if strings.HasPrefix(id, "-") {
			delete(s.historyBatch, id[1:])
		}
	}
	if stamp, ok := e.Tags["time"]; ok && (e.Command == "PRIVMSG" || (e.Command == "JOIN" && e.Source != nil && s.fold(e.Source.Name) != s.fold(s.nick))) {
		if when, err := time.Parse(time.RFC3339Nano, stamp); err == nil && when.Before(s.started.Truncate(time.Second)) {
			historical = true
		}
	}
	// A batched chat message is never an interactive command.
	batchedChat := tagged && e.Command == "PRIVMSG"
	if record.Channel != "" && !s.allowsChannel(record.Channel) {
		if e.Command == "JOIN" && e.Source != nil && s.fold(e.Source.Name) == s.fold(s.nick) {
			s.w.send("PART " + record.Channel)
		}
		return nil
	}
	if e.Command == "PRIVMSG" && len(e.Params) == 2 && s.g.Config.PrivateOwnerClaim && isVerify(e.Last()) {
		if !historical && !batchedChat && !e.Echo && s.ready && s.authed && s.fold(e.Params[0]) == s.fold(s.nick) && s.fold(s.nick) == s.fold(s.g.Config.Nick) {
			s.verifyOwner(e)
		}
		return nil
	}
	if !historical && !batchedChat && e.Command == "PRIVMSG" && len(e.Params) == 2 && record.Channel != "" {
		record.Body = s.g.Trace.Capture(record.Channel, e.Last(), s.mapping)
	}
	s.g.Journal.Emit(record)
	if !historical && !batchedChat && s.recordEcho(e) {
		return nil
	}
	if historical || batchedChat || e.Echo {
		return nil
	}
	if handled, err := s.register(e); handled || err != nil {
		return err
	}
	if !s.ready {
		return nil
	}
	s.observeUpstream(e)
	s.whoisNumeric(e)
	if err := s.roster(e); err != nil {
		return err
	}
	s.observeOwnerIdentity(e)
	switch e.Command {
	case "PART", "KICK", "QUIT", "NICK", "CHGHOST":
		s.checkAudience()
	}
	if e.Command != "PRIVMSG" || len(e.Params) != 2 {
		return nil
	}
	mask, valid := s.mask(e)
	if !valid || s.fold(e.Source.Name) == s.fold(s.nick) {
		return nil
	}
	ch := e.Params[0]
	if !addressing.Channel(ch) {
		return nil
	}
	members, joined := s.members[s.fold(ch)]
	if !joined {
		return nil
	}
	key := s.fold(e.Source.Name)
	if previous := members[key]; previous != "" && previous != mask {
		s.invalidateOwner(key)
	}
	members[key] = mask
	s.display(ch, e.Source.Name)
	if err := s.g.DB.Observe(mask); err != nil {
		return err
	}
	role, err := s.g.DB.Role(mask)
	if err != nil {
		return err
	}
	if role == "owner" && !s.ownerMessage(e, mask) {
		return nil
	}
	if !strings.HasPrefix(e.Last(), "!") {
		s.chat(ch, e.Source.Name, mask, e, role, time.Now())
	}
	return nil
}
