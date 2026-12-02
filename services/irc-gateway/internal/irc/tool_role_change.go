package irc

import (
	"database/sql"
	"errors"
	"github.com/lrstanley/girc"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func actionError(err error) v1.ToolResult {
	switch {
	case errors.Is(err, state.ErrDenied):
		return v1.ToolResult{Status: "not_permitted"}
	case errors.Is(err, sql.ErrNoRows):
		return v1.ToolResult{Status: "identity_not_found"}
	case errors.Is(err, state.ErrInvalidRule):
		return v1.ToolResult{Status: "invalid_rule"}
	default:
		return v1.ToolResult{Status: "storage_unavailable"}
	}
}
func (s *session) changeRole(q *question, a map[string]string) v1.ToolResult {
	nick, role := a["nick"], a["role"]
	if !girc.IsValidNick(nick) {
		return v1.ToolResult{Status: "invalid_nick"}
	}
	switch role {
	case "admin", "normal", "ignored", "delete":
	default:
		return v1.ToolResult{Status: "invalid_role"}
	}
	mask, explicit := q.explicitMasks[s.fold(nick)]
	if !explicit {
		mask, _ = s.resolve(nick)
	}
	if mask == "" {
		return v1.ToolResult{Status: "identity_unavailable", Data: "Give an exact identity or an unambiguous current nickname."}
	}
	if err := s.g.DB.SetRole(state.Actor{Mask: q.mask, Connection: s.id}, mask, role); err != nil {
		return actionError(err)
	}
	data := map[string]string{"nick": nick, "assignment": role}
	if role == "ignored" {
		s.checkAudience()
		data["channel_history"] = "retained"
	}
	return v1.ToolResult{Status: "ok", Data: data}
}
