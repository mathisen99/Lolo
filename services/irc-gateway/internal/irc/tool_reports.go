package irc

import (
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"

	v1 "lolo.local/contracts/v1"
)

func (s *session) reports(j toolJob, a map[string]string) v1.ToolResult {
	bad := v1.ToolResult{Status: "invalid_arguments"}
	q := j.q
	kind, body, status := a["kind"], strings.TrimSpace(a["description"]), a["status"]
	switch a["action"] {
	case "submit":
		if (kind != "bug" && kind != "feature") || body == "" || status != "" || a["id"] != "" || s.g.Trace.ChatText(body) != body {
			return bad
		}
		n, err := s.g.DB.SubmitReport(j.ctx, q.request.ID, q.mask, q.nick, q.request.Channel, kind, body)
		if err != nil {
			return actionError(err)
		}
		return v1.ToolResult{Status: "ok", Count: 1, Data: map[string]any{"id": n, "kind": kind, "filed": true}}
	case "list":
		if status == "" {
			status = "open"
		}
		if (kind != "" && kind != "bug" && kind != "feature") || (status != "open" && status != "closed" && status != "all") || body != "" {
			return bad
		}
		var after int64
		if cursor := a["id"]; cursor != "" {
			n, err := strconv.ParseInt(cursor, 10, 64)
			if err != nil || n < 1 {
				return bad
			}
			after = n
		}
		items, next, err := s.g.DB.ListReports(j.ctx, kind, status, after)
		if err != nil {
			return actionError(err)
		}
		return v1.ToolResult{Status: "ok", Count: len(items), Data: map[string]any{"reports": items, "next_after": next}}
	case "close":
		if kind != "" || body != "" || status != "" {
			return bad
		}
		var ids []int64
		for part := range strings.SplitSeq(a["id"], ",") {
			id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
			if err != nil || id < 1 {
				return bad
			}
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		missing, err := s.g.DB.CloseReports(j.ctx, q.mask, ids)
		if errors.Is(err, sql.ErrNoRows) {
			return v1.ToolResult{Status: "report_not_found", Data: map[string]any{"missing_id": missing}}
		}
		if err != nil {
			return actionError(err)
		}
		data := map[string]any{"ids": ids, "status": "closed"}
		if len(ids) == 1 {
			data["id"] = ids[0]
		} // Preserve the single-report receipt.
		return v1.ToolResult{Status: "ok", Count: len(ids), Data: data}
	}
	return bad
}
