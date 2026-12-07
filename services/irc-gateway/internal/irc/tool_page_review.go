package irc

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
	"strconv"
	"time"
)

func (s *session) pageAudience(p state.PageRequest) bool {
	if s.info[p.Room] == nil || s.members[p.Room][s.fold(p.Nick)] != p.Requester {
		return false
	}
	role, err := s.g.DB.Role(p.Requester)
	if err != nil || role == "ignored" {
		return false
	}
	paused, err := s.g.DB.ReplyPaused(p.Requester, p.Room, time.Now())
	return err == nil && !paused
}

func (s *session) reviewPage(j toolJob, id, decision string) v1.ToolResult {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n < 1 {
		return v1.ToolResult{Status: "invalid_id"}
	}
	now := time.Now()
	p, err := s.g.DB.PendingPage(j.q.key, n, now)
	if errors.Is(err, sql.ErrNoRows) {
		return v1.ToolResult{Status: "no_pending_request"}
	}
	if err != nil {
		return actionError(err)
	}
	if decision == "approve" && (!s.grants(j.q).Has(pageAction(p), "") || !s.pageAudience(p)) {
		return v1.ToolResult{Status: "requester_or_publish_permission_unavailable"}
	}
	if err = s.g.DB.DecidePage(p, j.q.mask, decision, now); err != nil {
		return actionError(err)
	}
	status := "declined"
	if decision == "approve" {
		status = "approved"
		// Reload durable approvals on the session loop, including after a restart.
		s.ai.loadedPages = false
		s.ai.nextPageCheck = time.Time{}
	}
	return v1.ToolResult{Status: "ok", Count: 1, Data: map[string]string{"id": id, "brief": p.Brief, "requester": p.Nick, "status": status}}
}

func (s *session) resumePages(now time.Time) {
	a := s.ai
	if a.loadedPages && len(a.readyPages) == 0 || now.Before(a.nextPageCheck) {
		return
	}
	a.nextPageCheck = now.Add(time.Second)
	if !a.loadedPages {
		pages, err := s.g.DB.ApprovedPages(now)
		if err != nil {
			return
		}
		a.readyPages = pages
		a.loadedPages = true
	}
	pending := a.readyPages[:0]
	for _, p := range a.readyPages {
		if now.UnixMilli() >= p.Expires {
			continue
		}
		if !s.pageAudience(p) || len(a.queue) > 0 || len(a.active) >= maxActiveQuestions {
			pending = append(pending, p)
			continue
		}
		role, err := s.g.DB.ChannelRole(p.Approver, p.Room)
		policy, e := s.g.DB.ToolPolicy()
		if err != nil || e != nil || !policy.Allows(role, pageAction(p), "") || !policy.Allows(role, toolspec.PageReview.Name, "") {
			pending = append(pending, p)
			continue
		}
		q := &question{page: &p, key: p.Room, room: s.info[p.Room], mask: p.Requester, nick: p.Nick, started: now,
			request: v1.Request{ID: rand.Text(), Bot: s.nick, Channel: p.Channel, Ask: v1.Line{MessageID: p.MessageID, Person: s.g.DB.MemoryPerson(p.Room, p.Requester), Speaker: p.Nick, Text: p.Question, Time: now.UTC().Format(time.RFC3339Nano)}}}
		s.activity(q, "question", "Building approved page", state.Event{Direction: "in", Body: p.Brief, Detail: "Approval " + strconv.FormatInt(p.ID, 10), Outcome: "approved"})
		if !s.enqueueQuestion(q) {
			pending = append(pending, p)
			continue
		}
		s.startQuestions()
	}
	a.readyPages = pending
}
