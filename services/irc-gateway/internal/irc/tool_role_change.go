package irc

import (
	"database/sql"
	"errors"
	"github.com/lrstanley/girc"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/addressing"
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

// Older workers omit scope. A bare admin grant is safe only in the originating room.
func roleScope(a map[string]string) string {
	if scope, ok := a["scope"]; ok {
		return scope
	}
	if a["role"] == "admin" {
		return "channel"
	}
	return "network"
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
	_, mask := s.preferenceTarget(q, nick)
	if mask == "" {
		return v1.ToolResult{Status: "identity_unavailable", Data: "Give an exact identity or an unambiguous current nickname."}
	}
	actor := state.Actor{Mask: q.mask, Connection: s.id}
	scope := roleScope(a)
	data := map[string]string{"nick": nick, "assignment": role, "scope": scope}
	var err error
	switch scope {
	case "channel", "only_channel":
		ch := a["channel"]
		if ch == "" {
			ch = q.request.Channel
		}
		if !addressing.Channel(ch) || role == "ignored" || scope == "only_channel" && role != "admin" {
			return v1.ToolResult{Status: "invalid_arguments"}
		}
		data["channel"] = ch
		err = s.g.DB.SetChannelAdmin(actor, mask, s.fold(ch), role, scope)
	case "network":
		if a["channel"] != "" {
			return v1.ToolResult{Status: "invalid_arguments"}
		}
		if _, explicit := a["scope"]; explicit {
			err = s.g.DB.SetRole(actor, mask, role)
		} else {
			err = s.g.DB.SetLegacyRole(actor, mask, role)
		}
	default:
		return v1.ToolResult{Status: "invalid_arguments"}
	}
	if errors.Is(err, state.ErrNetworkAdmin) {
		return v1.ToolResult{Status: "network_admin_active", Data: "This identity already has network-wide admin. Restrict it with only_channel if the owner asks to narrow its rights."}
	}
	if errors.Is(err, state.ErrScopeRequired) {
		return v1.ToolResult{Status: "role_scope_required", Data: "This identity holds channel admin grants. An explicit scope is required to change them."}
	}
	if err != nil {
		return actionError(err)
	}
	s.checkAudience()
	if role == "ignored" {
		data["channel_history"] = "retained"
	}
	return v1.ToolResult{Status: "ok", Data: data}
}
