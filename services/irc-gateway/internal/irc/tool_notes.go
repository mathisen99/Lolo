package irc

import (
	"database/sql"
	"errors"
	"lolo.local/contracts/ircformat"
	v1 "lolo.local/contracts/v1"
	"strconv"
	"strings"
)

func (s *session) manageNotes(j toolJob, a map[string]string) v1.ToolResult {
	q := j.q
	scope, op, body := a["scope"], a["action"], strings.TrimSpace(a["text"])
	if scope == "" {
		scope = "personal"
	}
	bad := v1.ToolResult{Status: "invalid_arguments"}
	if (scope != "personal" && scope != "channel") || s.g.Trace.ChatText(body) != body {
		return bad
	}
	if op == "list" || op == "find" {
		if a["id"] != "" || (op == "find") != (body != "") {
			return bad
		}
		list, e := s.g.DB.Notes(j.ctx, q.key, q.mask, scope, body)
		if e != nil {
			return actionError(e)
		}
		for _, n := range list {
			for _, u := range pasteLink.FindAllString(ircformat.PlainLinks(n.Text), -1) {
				u = strings.TrimRight(u, ".,!?")
				if v1.ViewerURL(u) || v1.ImageURL(u) {
					q.knownLinks = append(q.knownLinks, u)
				}
			}
		}
		return v1.ToolResult{Status: "ok", Count: len(list), Data: list}
	}
	id, e := strconv.ParseInt(a["id"], 10, 64)
	if op == "save" {
		if a["id"] != "" {
			return bad
		}
	} else if e != nil || id <= 0 {
		return bad
	}
	if (op == "forget") != (body == "") {
		return bad
	}
	id, e = s.g.DB.ChangeNote(j.ctx, q.key, q.mask, scope, op, body, q.request.ID, id)
	if errors.Is(e, sql.ErrNoRows) {
		return v1.ToolResult{Status: "note_unavailable"}
	}
	if e != nil {
		return actionError(e)
	}
	return v1.ToolResult{Status: "ok", Count: 1, Data: map[string]any{"id": id, "action": op, "scope": scope}}
}
