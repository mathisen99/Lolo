package irc

import (
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
	"strconv"
	"strings"
	"time"
)

func (s *session) requestPage(j toolJob, brief string, target ...string) v1.ToolResult {
	q := j.q
	brief = strings.TrimSpace(brief)
	if brief == "" || s.g.Trace.ChatText(brief) != brief {
		return v1.ToolResult{Status: "invalid_brief"}
	}
	p := state.PageRequest{Channel: q.request.Channel, Room: q.key, Requester: q.mask, Nick: q.nick, MessageID: q.request.Ask.MessageID, Question: q.request.Ask.Text, Brief: brief}
	if len(target) > 0 {
		if !s.g.DB.OwnsPage(j.ctx, q.key, target[0]) {
			return v1.ToolResult{Status: "no_page_receipt_in_channel"}
		}
		p.Target = target[0]
	}
	id, saved, err := s.g.DB.RequestPage(j.ctx, p, q.request.ID, time.Now())
	if err != nil {
		return actionError(err)
	}
	q.approvalTag = "#" + strconv.FormatInt(id, 10)
	q.approvalReceipt = "Page request " + q.approvalTag + " · " + saved
	return v1.ToolResult{Status: "ok", Count: 1, Data: map[string]string{"id": strconv.FormatInt(id, 10), "brief": saved, "status": "awaiting_moderator_approval"}}
}

func pageAction(p state.PageRequest) string {
	if p.Target != "" {
		return toolspec.RevisePage.Name
	}
	return toolspec.PublishPage.Name
}
func (s *session) approvedPageAllowed(q *question, policy toolspec.Policy) bool {
	if q.page == nil {
		return false
	}
	role, err := s.g.DB.ChannelRole(q.page.Approver, q.page.Room)
	return err == nil && policy.Allows(role, pageAction(*q.page), "") && policy.Allows(role, toolspec.PageReview.Name, "") && s.g.DB.PageBuildAuthorized(q.page.ID, q.request.ID, q.mask)
}
