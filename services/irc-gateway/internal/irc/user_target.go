package irc

import (
	"strings"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
)

type userTarget struct{ mask, nick string }

func (j toolJob) subject() userTarget {
	if j.target.mask != "" {
		return j.target
	}
	return userTarget{j.q.mask, j.q.nick}
}

// Owner targets may be offline. Never guess which of several stored identities
// a nickname denotes, or use stale observations for an unresolved live member.
func (s *session) ownerTarget(q *question, nick string) (userTarget, bool) {
	if !girc.IsValidNick(nick) || len(nick) > 64 || strings.ContainsAny(nick, "?*, :\r\n\x00") {
		return userTarget{}, false
	}
	key := s.fold(nick)
	if mask, supplied := q.explicitMasks[key]; supplied {
		return userTarget{mask, nick}, mask != ""
	}
	if key == s.fold(q.nick) {
		return userTarget{q.mask, q.nick}, true
	}
	if mask, ok := s.resolve(nick); ok {
		if atAsk, seen := q.membersAtAsk[key]; seen && atAsk != mask {
			return userTarget{}, false
		}
		return userTarget{mask, nick}, true
	}
	for _, members := range s.members {
		if _, present := members[key]; present {
			return userTarget{}, false
		}
	}
	if atAsk := q.membersAtAsk[key]; atAsk != "" {
		return userTarget{atAsk, nick}, true
	}
	masks, err := s.g.DB.ReminderMasks(q.ctx, key)
	if err != nil || len(masks) != 1 {
		return userTarget{}, false
	}
	return userTarget{masks[0], nick}, true
}

func (s *session) selectUserTarget(j *toolJob, a map[string]string) v1.ToolResult {
	nick, selected := a["target_nick"]
	if !selected {
		return v1.ToolResult{}
	}
	role, err := s.g.DB.Role(j.q.mask)
	if j.call.Phase == "route_recall" || !j.q.request.OwnerUserTargets || err != nil || role != "owner" || !toolspec.UserTarget(j.call.Name) || (j.call.Agent != "" && j.call.Agent != "main") {
		return v1.ToolResult{Status: "not_permitted"}
	}
	delete(a, "target_nick")
	if nick == "" {
		return v1.ToolResult{}
	}
	switch j.call.Name {
	case toolspec.History.Name, toolspec.TaskActivity.Name:
		if a["scope"] != "self" {
			return v1.ToolResult{Status: "invalid_scope"}
		}
	case toolspec.PageStatus.Name:
		if a["action"] != "own" {
			return v1.ToolResult{Status: "invalid_arguments"}
		}
	}
	target, ok := s.ownerTarget(j.q, nick)
	if !ok {
		return v1.ToolResult{Status: "identity_unavailable", Data: "Supply a known, unambiguous nick or the exact IRC identity."}
	}
	if target.mask != j.q.mask {
		j.target = target
		j.q.usedOwnerTarget = true
	}
	return v1.ToolResult{}
}
