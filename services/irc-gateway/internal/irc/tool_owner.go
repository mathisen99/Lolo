package irc

import (
	"database/sql"
	"errors"
	v1 "lolo.local/contracts/v1"
)

func (s *session) ownerTool(q *question) v1.ToolResult {
	role, err := s.g.DB.Role(q.mask)
	if err != nil {
		return v1.ToolResult{Status: "unavailable"}
	}
	var owner string
	if err = s.g.DB.QueryRow("SELECT substr(mask,1,instr(mask,'!')-1) FROM users WHERE network=? AND role='owner'", s.g.DB.Network).Scan(&owner); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return v1.ToolResult{Status: "unavailable"}
	}
	if s.fold(owner) == s.fold("Mathisen") {
		owner = "Mathisen"
	}
	return v1.ToolResult{Status: "ok", Count: 1, Data: map[string]any{"creator": "Mathisen", "owner": owner, "asker_is_owner": role == "owner"}}
}
