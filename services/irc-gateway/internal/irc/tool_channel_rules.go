package irc

import (
	"database/sql"
	"errors"
	"strings"

	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func (s *session) channelRules(j toolJob, args map[string]string) v1.ToolResult {
	action, key, rule := args["action"], args["key"], strings.TrimSpace(args["rule"])
	if action == "list" && key == "" && rule == "" {
		rules, err := s.g.DB.ChannelRules(j.ctx, j.q.key)
		if err != nil {
			return actionError(err)
		}
		return v1.ToolResult{Status: "ok", Count: len(rules), Data: map[string]any{"channel": j.q.request.Channel, "rules": rules}}
	}
	if (action != "set" && action != "remove") || !preferenceKey.MatchString(key) || (action == "set") != (rule != "") || s.g.Trace.ChatText(rule) != rule {
		return v1.ToolResult{Status: "invalid_arguments"}
	}
	err := s.g.DB.SetChannelRule(j.ctx, j.q.mask, j.q.key, key, rule)
	if errors.Is(err, sql.ErrNoRows) {
		return v1.ToolResult{Status: "rule_not_found"}
	}
	if errors.Is(err, state.ErrPreferenceLimit) {
		return v1.ToolResult{Status: "preference_limit", Data: "Shorten or remove an existing channel rule to make room."}
	}
	if err != nil {
		return actionError(err)
	}
	return v1.ToolResult{Status: "ok", Count: 1, Data: map[string]string{"channel": j.q.request.Channel, "action": action, "key": key}}
}
