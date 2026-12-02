package irc

import (
	"github.com/lrstanley/girc"
	"lolo.local/irc-gateway/internal/state"
	"strconv"
	"strings"
	"time"
)

type upstreamObservation struct {
	state                 string
	at, signon, lastProbe time.Time
	networkCol, ircCol    int
	header                bool
}

func (s *session) probeUpstream(now time.Time) {
	if !s.ready || s.g.Config.Bouncer == nil || now.Sub(s.upstream.lastProbe) < 2*time.Minute {
		return
	}
	s.upstream.lastProbe = now
	s.upstream.header = false
	s.w.send("PRIVMSG *status :ListNetworks")
	s.w.send("WHOIS " + s.nick + " " + s.nick)
}
func (s *session) observeUpstream(e *girc.Event) {
	if s.g.Config.Bouncer == nil || e.Source == nil {
		return
	}
	o := &s.upstream
	if e.Command == "317" && e.Source.Ident == "" && e.Source.Host == "" && len(e.Params) >= 4 && s.fold(e.Params[1]) == s.fold(s.nick) {
		sec, err := strconv.ParseInt(e.Params[3], 10, 64)
		if err == nil && sec > 0 && sec <= time.Now().Unix() {
			o.signon = time.Unix(sec, 0)
			s.g.Journal.Emit(state.Event{Component: "irc", Level: "INFO", Connection: s.id, Name: "irc.upstream_signon", Summary: "Upstream server reported nick sign-on", Outcome: o.signon.UTC().Format(time.RFC3339)})
		}
		return
	}
	if (e.Command != "PRIVMSG" && e.Command != "NOTICE") || e.Source.Name != "*status" || e.Source.Host != "znc.in" || len(e.Params) != 2 || s.fold(e.Params[0]) != s.fold(s.nick) || time.Since(o.lastProbe) > 30*time.Second {
		return
	}
	parts := strings.Split(strings.Trim(strings.TrimSpace(e.Last()), "|"), "|")
	for i := range parts {
		parts[i] = strings.ToLower(strings.TrimSpace(parts[i]))
	}
	if len(parts) < 2 {
		return
	}
	netCol, ircCol := -1, -1
	for i, v := range parts {
		switch v {
		case "network":
			netCol = i
		case "on irc", "connected":
			ircCol = i
		}
	}
	if netCol >= 0 && ircCol >= 0 {
		o.networkCol, o.ircCol, o.header = netCol, ircCol, true
		return
	}
	_, network, _ := strings.Cut(s.g.Config.Bouncer.Username, "/")
	if !o.header || max(o.ircCol, o.networkCol) >= len(parts) || !strings.EqualFold(parts[o.networkCol], network) {
		return
	}
	status := ""
	switch parts[o.ircCol] {
	case "yes", "connected", "true":
		status = "connected"
	case "no", "disconnected", "false":
		status = "disconnected"
	}
	if status == "" {
		return
	}
	o.state = status
	o.at = time.Now()
	if status == "disconnected" {
		o.signon = time.Time{}
	}
	s.g.Journal.Emit(state.Event{Component: "irc", Level: "INFO", Connection: s.id, Name: "irc.upstream", Outcome: status, Summary: "ZNC reports upstream " + status})
}
