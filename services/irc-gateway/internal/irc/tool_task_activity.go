package irc

import (
	"context"
	"strconv"
	"time"

	v1 "lolo.local/contracts/v1"
)

func (s *session) taskActivity(j toolJob, a map[string]string) v1.ToolResult {
	bad := v1.ToolResult{Status: "invalid_arguments"}
	scope, view := a["scope"], a["view"]
	if scope != "self" && scope != "channel" || view != "list" && view != "inspect" {
		return bad
	}
	offset := 0
	if raw := a["offset"]; raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			return bad
		}
		offset = n
	}
	q := j.q
	ref, query := a["reference"], a["query"]
	limit, skip := 11, offset
	if view == "list" {
		if ref != "" {
			return bad
		}
	} else {
		if query != "" {
			return bad
		}
		limit, skip = 1, 0
	}
	flush, cancel := context.WithTimeout(j.ctx, 250*time.Millisecond)
	err := s.g.Journal.Flush(flush)
	cancel()
	if err != nil {
		return v1.ToolResult{Status: "unavailable"}
	}
	tasks, err := s.g.DB.FindTasks(j.ctx, q.request.Channel, q.key, j.subject().mask, q.request.ID, scope, ref, query, j.start, limit, skip)
	if err != nil {
		return v1.ToolResult{Status: "unavailable"}
	}
	if view == "list" {
		data := map[string]any{"requests": tasks[:min(len(tasks), 10)]}
		if len(tasks) > 10 {
			data["next_offset"] = offset + 10
		}
		return v1.ToolResult{Status: "ok", Count: min(len(tasks), 10), Data: data}
	}
	if len(tasks) == 0 {
		return v1.ToolResult{Status: "task_not_found"}
	}
	log, err := s.g.DB.TaskLog(j.ctx, tasks[0], q.request.Channel, offset, j.start)
	if err != nil {
		return v1.ToolResult{Status: "unavailable"}
	}
	result := v1.ToolResult{Status: "ok", Count: len(log.Events), Data: log}
	if log.Game != nil && log.Game.ViewerURL != "" {
		q.knownLinks = append(q.knownLinks, log.Game.ViewerURL)
		result.SourceURLs = []string{log.Game.ViewerURL}
	}
	return result
}
