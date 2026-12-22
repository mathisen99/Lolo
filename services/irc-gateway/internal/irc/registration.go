package irc

import (
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/lrstanley/girc"
)

func (s *session) cap(e *girc.Event) error {
	if len(e.Params) < 3 {
		return nil
	}
	sub := e.Params[1]
	caps := strings.Fields(e.Last())
	switch sub {
	case "LS":
		for _, token := range caps {
			k, v, _ := strings.Cut(token, "=")
			s.caps[k] = v
		}
		if len(e.Params) > 3 && e.Params[2] == "*" {
			return nil
		}
		var wants []string
		for _, k := range []string{"multi-prefix", "userhost-in-names", "chghost", "batch", "server-time", "account-tag", "account-notify", "message-tags", "echo-message"} {
			if _, ok := s.caps[k]; ok {
				wants = append(wants, k)
			}
		}
		if s.g.Config.User != "" {
			v, ok := s.caps["sasl"]
			if !ok || (v != "" && !strings.Contains(","+strings.ToUpper(v)+",", ",PLAIN,")) {
				return errAuth
			}
			wants = append(wants, "sasl")
		}
		if len(wants) == 0 {
			return s.w.write("CAP END")
		}
		return s.w.write("CAP REQ :" + strings.Join(wants, " "))
	case "NEW":
		// ZNC advertises upstream account capabilities after registration.
		// Request them immediately, but trust account tags only after ACK.
		if !s.ready {
			return nil
		}
		var wants []string
		for _, token := range caps {
			name, _, _ := strings.Cut(token, "=")
			if (name == "account-tag" || name == "account-notify") && !s.enabled[name] {
				wants = append(wants, name)
			}
		}
		if len(wants) > 0 {
			return s.w.write("CAP REQ :" + strings.Join(wants, " "))
		}
	case "ACK":
		for _, name := range caps {
			s.enabled[name] = true
			if name == "account-tag" {
				s.g.log(s.id, "INFO", "irc.account_tag", "Negotiated IRC account tags")
			}
		}
		if s.ready {
			return nil
		}
		if s.enabled["message-tags"] && s.enabled["echo-message"] {
			s.g.log(s.id, "INFO", "irc.reply_tags", "Negotiated message tags and message echoes for direct replies")
		}
		if s.g.Config.User != "" {
			for _, k := range caps {
				if k == "sasl" {
					return s.w.write("AUTHENTICATE PLAIN")
				}
			}
			return errAuth
		}
		return s.w.write("CAP END")
	case "DEL":
		for _, name := range caps {
			delete(s.enabled, name)
		}
	case "NAK":
		if s.ready {
			return nil
		}
		if s.g.Config.User != "" {
			return errAuth
		}
		return s.w.write("CAP END")
	}
	return nil
}
func (s *session) register(e *girc.Event) (bool, error) {
	switch e.Command {
	case "CAP":
		return true, s.cap(e)
	case "AUTHENTICATE":
		if s.g.Config.User == "" || e.Last() != "+" {
			return true, errAuth
		}
		data := base64.StdEncoding.EncodeToString([]byte("\x00" + s.g.Config.User + "\x00" + s.g.Config.Pass))
		for len(data) >= 400 {
			if err := s.w.write("AUTHENTICATE " + data[:400]); err != nil {
				return true, err
			}
			data = data[400:]
		}
		if data == "" {
			data = "+"
		}
		return true, s.w.write("AUTHENTICATE " + data)
	case "903", "907":
		s.authed = true
		return true, s.w.write("CAP END")
	case "902", "904", "905", "906":
		if s.g.Config.User != "" {
			return true, errAuth
		}
	case "433", "436", "437":
		if !s.ready {
			if s.collisions >= 5 {
				return true, errors.New("no available nickname")
			}
			s.collisions++
			s.nick = s.g.Config.Nick + strings.Repeat("_", s.collisions)
			return true, s.w.write("NICK " + s.nick)
		}
	case "001":
		if s.ready || len(e.Params) == 0 {
			return true, nil
		}
		if s.g.Config.User != "" && !s.authed {
			return true, errAuth
		}
		if s.g.Config.Bouncer != nil {
			// The pinned or PKI-verified bouncer accepted this network login.
			s.authed = true
		}
		s.nick = e.Params[0]
		s.ready = true
		s.registeredAt = time.Now()
		s.g.registrations++
		s.scheduleNickRecovery()
		s.g.phase("registered")
		s.g.log(s.id, "INFO", "irc.registered", "Registered as "+s.nick)
		channels, err := s.g.DB.Channels()
		if err != nil {
			return true, err
		}
		for _, ch := range channels {
			s.requestChannel(ch, true)
		}
		return true, nil
	case "464", "465":
		return true, errAuth
	case "ERROR":
		if strings.Contains(strings.ToLower(e.Last()), "sasl") {
			return true, errAuth
		}
		return true, errors.New("server closed the IRC session")
	}
	return false, nil
}
