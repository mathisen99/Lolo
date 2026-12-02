package irc

import (
	"strings"

	"github.com/lrstanley/girc"
	"lolo.local/irc-gateway/internal/state"
)

func isVerify(input string) bool {
	command, _, _ := strings.Cut(input, " ")
	return strings.EqualFold(command, "VERIFY")
}

func (s *session) verifyOwner(e *girc.Event) {
	fields := strings.Fields(e.Last())
	mask, ok := s.mask(e)
	if !ok || len(fields) != 2 || s.fold(e.Source.Name) == s.fold(s.nick) {
		return
	}
	reply := "Owner verification failed."
	if s.g.DB.Claim(state.Actor{Mask: mask, Connection: s.id}, fields[1]) == nil {
		reply = "Owner verified on this network."
	}
	s.w.send("NOTICE " + e.Source.Name + " :" + reply)
}
