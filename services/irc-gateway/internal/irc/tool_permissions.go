package irc

import (
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func (s *session) managePolicy(q *question, name string, a map[string]string) v1.ToolResult {
	role, err := s.g.DB.Role(q.mask)
	if err != nil || role != "owner" {
		return v1.ToolResult{Status: "not_permitted"}
	}
	if name == toolspec.PolicyChange.Name {
		if err = s.g.DB.SetToolRule(state.Actor{Mask: q.mask, Connection: s.id}, a["rule"], a["level"]); err != nil {
			return actionError(err)
		}
	}
	policy, err := s.g.DB.ToolPolicy()
	if err != nil {
		return actionError(err)
	}
	if name == toolspec.PolicyChange.Name {
		return v1.ToolResult{Status: "ok", Data: map[string]any{"rule": a["rule"], "effective": policy.Level(a["rule"])}}
	}
	rules := map[string]toolspec.Level{}
	for _, d := range toolspec.All {
		rules[d.Name] = policy.Level(d.Name)
		for _, op := range d.Operations {
			k := d.Name + "." + op.Name
			rules[k] = policy.Level(k)
		}
	}
	return v1.ToolResult{Status: "ok", Count: len(rules), Data: rules}
}
