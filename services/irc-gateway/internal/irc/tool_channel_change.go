package irc

import (
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/actions"
	"lolo.local/irc-gateway/internal/addressing"
	"lolo.local/irc-gateway/internal/state"
)

func (s *session) changeChannel(j toolJob, a map[string]string) {
	q := j.q
	ch, action := a["channel"], a["action"]
	if !addressing.Channel(ch) || (action != "join" && action != "leave") {
		s.toolDone(j, v1.ToolResult{Status: "invalid_arguments"})
		return
	}
	if !s.allowsChannel(ch) {
		s.toolDone(j, v1.ToolResult{Status: "not_permitted"})
		return
	}
	join := action == "join"
	access := actions.Access{DB: s.g.DB, Actor: state.Actor{Mask: q.mask, Connection: s.id}, Mapping: s.mapping}
	if err := access.Channel(ch, join); err != nil {
		s.toolDone(j, actionError(err))
		return
	}
	s.requestChannel(ch, join, j)
}
