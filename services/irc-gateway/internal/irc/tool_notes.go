package irc

import (
	"database/sql"
	"errors"
	"lolo.local/contracts/ircformat"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/addressing"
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
	channel, paged := a["channel"]
	read := op == "list" || op == "find"
	if channel != "" && (!read && j.target.mask == "" || scope != "personal" || !addressing.Channel(channel)) {
		return bad
	}
	if (scope != "personal" && scope != "channel") || s.g.Trace.ChatText(body) != body {
		return bad
	}
	if read {
		if (op == "find") != (body != "") {
			return bad
		}
		var before int64
		if cursor := a["id"]; cursor != "" {
			n, err := strconv.ParseInt(cursor, 10, 64)
			if !paged || err != nil || n <= 0 {
				return bad
			}
			before = n
		}
		room := q.key
		if paged && scope == "personal" {
			room = s.fold(channel)
		}
		page, e := s.g.DB.Notes(j.ctx, room, j.subject().mask, scope, body, before, j.target.mask != "")
		if e != nil {
			return actionError(e)
		}
		for _, n := range page.Notes {
			for _, u := range pasteLink.FindAllString(ircformat.PlainLinks(n.Text), -1) {
				u = strings.TrimRight(u, ".,!?")
				if v1.ViewerURL(u) || v1.ImageURL(u) {
					q.knownLinks = append(q.knownLinks, u)
				}
			}
		}
		result := v1.ToolResult{Status: "ok", Count: len(page.Notes), Data: page}
		if !paged {
			result.Data = page.Notes
		}
		return result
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
	room := q.key
	if j.target.mask != "" && scope == "personal" && (channel != "" || op != "save") {
		room = s.fold(channel)
	}
	id, e = s.g.DB.ChangeNote(j.ctx, room, j.subject().mask, scope, op, body, q.request.ID, id, j.target.mask != "")
	if errors.Is(e, sql.ErrNoRows) {
		return v1.ToolResult{Status: "note_unavailable"}
	}
	if e != nil {
		return actionError(e)
	}
	return v1.ToolResult{Status: "ok", Count: 1, Data: map[string]any{"id": id, "action": op, "scope": scope}}
}
