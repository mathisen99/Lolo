package irc

import (
	"errors"
	"regexp"
	"strings"

	"github.com/lrstanley/girc"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

var preferenceKey = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

func (s *session) preferenceTarget(q *question, nick string) (scope, mask string) {
	if nick == "" {
		return "self", q.mask
	}
	if !girc.IsValidNick(nick) {
		return "others", ""
	}
	key := s.fold(nick)
	if m, explicit := q.explicitMasks[key]; explicit {
		if m == q.mask {
			return "self", m
		}
		return "others", m
	}
	if key == s.fold(q.nick) {
		return "self", q.mask
	}
	if q.request.OwnerUserTargets {
		role, err := s.g.DB.Role(q.mask)
		if err == nil && role == "owner" {
			target, _ := s.ownerTarget(q, nick)
			if target.mask != "" {
				q.usedOwnerTarget = true
			}
			return "others", target.mask
		}
	}
	m, _ := s.resolve(nick)
	return "others", m
}

func (s *session) preferences(j toolJob, a map[string]string, target string) v1.ToolResult {
	if target == "" {
		return v1.ToolResult{Status: "identity_unavailable", Data: "Supply an unambiguous current nickname or exact identity."}
	}
	key, rule := a["key"], strings.TrimSpace(a["rule"])
	bad := v1.ToolResult{Status: "invalid_arguments"}
	switch a["action"] {
	case "list":
		if key != "" || rule != "" {
			return bad
		}
		prefs, err := s.g.DB.ReplyPreferences(j.ctx, target)
		if err != nil {
			return actionError(err)
		}
		return v1.ToolResult{Status: "ok", Count: len(prefs), Data: map[string]any{"rules": prefs}}
	case "set", "remove":
		if !preferenceKey.MatchString(key) || (a["action"] == "set") != (rule != "") || s.g.Trace.ChatText(rule) != rule {
			return bad
		}
		err := s.g.DB.SetPreference(j.ctx, j.q.mask, target, key, rule)
		if errors.Is(err, state.ErrPreferenceLimit) {
			return v1.ToolResult{Status: "preference_limit", Data: "Shorten or remove existing preferences to make room."}
		}
		if err != nil {
			return actionError(err)
		}
		nick, _, _ := strings.Cut(target, "!")
		return v1.ToolResult{Status: "ok", Count: 1, Data: map[string]string{"target": nick, "action": a["action"], "key": key, "rule": rule}}
	}
	return bad
}
