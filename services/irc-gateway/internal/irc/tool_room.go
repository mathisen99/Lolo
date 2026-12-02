package irc

import (
	v1 "lolo.local/contracts/v1"
	"sort"
)

func (s *session) roomTool(q *question, a map[string]string) v1.ToolResult {
	room := q.room
	members := s.members[q.key]
	data := map[string]any{"network": s.network(), "channel": q.request.Channel, "bot": s.nick, "topic": s.g.Trace.ChatText(room.topic), "total": len(members), "roster_complete": room.namesComplete}
	if nick := a["nick"]; nick != "" {
		_, found := members[s.fold(nick)]
		data["present"] = found
		data["nick"] = s.displayName(q.key, s.fold(nick))
		return v1.ToolResult{Status: "ok", Count: 1, Data: data}
	}
	keys := make([]string, 0, len(members))
	for k := range members {
		if k > s.fold(a["after"]) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if len(keys) > 80 {
		keys = keys[:80]
		data["next_after"] = keys[len(keys)-1]
	}
	for i, k := range keys {
		keys[i] = s.displayName(q.key, k)
	}
	data["members"] = keys
	return v1.ToolResult{Status: "ok", Count: len(keys), Data: data}
}
