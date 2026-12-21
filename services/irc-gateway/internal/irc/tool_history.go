package irc

import (
	"context"
	"errors"
	"lolo.local/contracts/modelpolicy"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type historyRead struct {
	job                     toolJob
	query                   state.MemoryQuery
	view, scope, memberMask string
	zone                    *time.Location
}

type historyResult struct {
	read historyRead
	page state.MemoryPage
	err  error
}

func (s *session) prepareHistory(j toolJob, a map[string]string) (historyRead, v1.ToolResult) {
	now := j.q.started.Truncate(time.Millisecond)
	loc, err := location(a["zone"])
	if err != nil || a["zone"] == "Local" {
		return historyRead{}, v1.ToolResult{Status: "unknown_timezone"}
	}
	floor := now.UTC().AddDate(0, 0, -90)
	search := state.MemoryQuery{Room: j.q.key, Exclude: j.q.request.Ask.MessageID, From: floor, Until: now, Topic: strings.TrimSpace(a["keywords"])}
	view, paged := a["view"]
	if !paged {
		view = "newest"
		if a["scope"] == "self" && search.Topic == "" && a["from"] == "" && a["through"] == "" {
			view = "sample"
		}
	}
	switch view {
	case "message":
		if !j.q.request.ChannelContext || search.Topic == "" {
			return historyRead{}, v1.ToolResult{Status: "invalid_message_id"}
		}
		search.MessageID, search.Topic = search.Topic, ""
	case "newest", "oldest", "sample", "count":
		search.View = view
	default:
		return historyRead{}, v1.ToolResult{Status: "invalid_view"}
	}
	if raw := a["offset"]; raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || (view == "count" && n != 0) {
			return historyRead{}, v1.ToolResult{Status: "invalid_offset"}
		}
		search.Offset = n
	}
	var requestedFrom time.Time
	if a["from"] != "" {
		d, e := boundary(a["from"], loc, now)
		if e != nil {
			return historyRead{}, v1.ToolResult{Status: "invalid_date"}
		}
		requestedFrom = d
		if d.After(floor) {
			search.From = d
		}
	}
	if a["through"] != "" {
		d, e := boundary(a["through"], loc, now)
		if e != nil {
			return historyRead{}, v1.ToolResult{Status: "invalid_date"}
		}
		if !requestedFrom.IsZero() && d.Before(requestedFrom) {
			return historyRead{}, v1.ToolResult{Status: "invalid_date_range"}
		}
		d = d.AddDate(0, 0, 1)
		if d.Before(now) {
			search.Until = d
		}
	}
	if search.From.After(search.Until) || !search.Until.After(floor) {
		return historyRead{}, v1.ToolResult{Status: "outside_archive_window", Data: map[string]string{
			"available_from": floor.In(loc).Format(time.RFC3339Nano), "available_until": now.In(loc).Format(time.RFC3339Nano), "timezone": loc.String(),
		}}
	}
	switch a["scope"] {
	case "self":
		search.Self = true
		search.Person = s.g.DB.MemoryPerson(j.q.key, j.subject().mask)
	case "channel":
		if search.MessageID == "" && search.Topic == "" && (a["speaker"] != "" || (a["from"] == "" && a["through"] == "")) {
			return historyRead{}, v1.ToolResult{Status: "topic_or_date_required"}
		}
		if nick := a["speaker"]; nick != "" {
			search.Nick = s.fold(nick)
			if search.Nick == s.fold(s.nick) {
				search.Person = "bot"
			} else if mask := s.members[j.q.key][search.Nick]; mask != "" {
				search.Person = s.g.DB.MemoryPerson(j.q.key, mask)
			}
		}
	default:
		return historyRead{}, v1.ToolResult{Status: "invalid_scope"}
	}
	return historyRead{job: j, query: search, view: view, scope: a["scope"], memberMask: s.members[j.q.key][search.Nick], zone: loc}, v1.ToolResult{}
}

func (s *session) startHistory(j toolJob, args map[string]string) {
	read, result := s.prepareHistory(j, args)
	if result.Status != "" {
		s.toolDone(j, result)
		return
	}
	// Two active questions can each submit their full permitted tool budget.
	if len(s.historyPending) >= maxActiveQuestions*modelpolicy.MaxTools {
		s.toolDone(j, v1.ToolResult{Status: "limit"})
		return
	}
	s.historyPending = append(s.historyPending, read)
	s.nextHistory()
}

func (s *session) nextHistory() {
	if s.historyRunning || len(s.historyPending) == 0 {
		return
	}
	read := s.historyPending[0]
	s.historyPending[0] = historyRead{}
	s.historyPending = s.historyPending[1:]
	s.historyRunning = true
	sessionCtx := s.ai.ctx
	lookup := s.readArchive
	s.historyWG.Add(1)
	go func() {
		defer s.historyWG.Done()
		ctx, cancel := context.WithCancel(read.job.q.ctx)
		defer cancel()
		stop := context.AfterFunc(read.job.ctx, cancel)
		defer stop()
		stopSession := context.AfterFunc(sessionCtx, cancel)
		defer stopSession()
		page, err := lookup(ctx, read.query)
		select {
		case s.historyFinished <- historyResult{read, page, err}:
		case <-sessionCtx.Done():
		}
	}()
}

func (s *session) finishHistory(done historyResult) {
	s.historyRunning = false
	defer s.nextHistory()
	read := done.read
	j := read.job
	q := j.q
	result := v1.ToolResult{Status: "request_unavailable"}
	if j.ctx.Err() == nil && q.ctx.Err() == nil && s.ai.active[q.request.ID] == q && !q.generated && s.current(q) {
		switch {
		case !s.grants(q).Has(toolspec.History.Name, read.scope) || q.request.ToolAccess != nil && !q.request.ToolAccess.Has(toolspec.History.Name, read.scope):
			result.Status = "not_permitted"
		case read.query.Nick != "" && s.members[q.key][read.query.Nick] != read.memberMask:
			result.Status = "ambiguous_speaker"
		case errors.Is(done.err, state.ErrAmbiguousSpeaker):
			result.Status = "ambiguous_speaker"
		case done.err != nil:
			result.Status = "unavailable"
		default:
			result = s.historyPage(read, done.page)
		}
	}
	s.toolDone(j, result)
}

func (s *session) historyPage(read historyRead, page state.MemoryPage) v1.ToolResult {
	j, search, view, loc := read.job, read.query, read.view, read.zone
	for _, lines := range [][]v1.Line{page.Matches, page.Context} {
		for i := range lines {
			line := &lines[i]
			if t, err := time.Parse(time.RFC3339Nano, line.Time); err == nil {
				line.Time = t.In(loc).Format(time.RFC3339Nano)
			}
			if !j.q.request.ChannelContext && len(line.Text) > 600 {
				end := 600
				for !utf8.RuneStart(line.Text[end]) {
					end--
				}
				line.Text = line.Text[:end] + "…"
			}
		}
	}
	if j.q.request.ChannelContext {
		j.q.recalled = v1.MergeLines(j.q.recalled, page.Matches, page.Context)
	}
	data := map[string]any{
		"total_matches": page.Total, "returned_matches": len(page.Matches), "excerpts": page.Matches,
		"view": view, "timezone": loc.String(), "from_inclusive": search.From.In(loc).Format(time.RFC3339Nano),
		"until_exclusive": search.Until.In(loc).Format(time.RFC3339Nano),
	}
	if len(page.Context) > 0 {
		data["surrounding_context"] = page.Context
	}
	if next := search.Offset + len(page.Matches); len(page.Matches) > 0 && next < page.Total {
		data["next_offset"] = strconv.Itoa(next)
	}
	if read.scope == "self" && j.target.mask == "" {
		if role, _ := s.g.DB.Role(j.q.mask); role == "owner" {
			data["verified_role"] = "owner"
			data["creator"] = "Mathisen"
		}
	}
	status := "ok"
	if page.Total == 0 {
		status = "no_matches"
	}
	return v1.ToolResult{Status: status, Count: page.Total, Data: data}
}
