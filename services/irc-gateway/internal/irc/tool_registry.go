package irc

import (
	"fmt"
	"lolo.local/contracts/ircformat"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
	"slices"
	"strings"
	"time"
)

type toolUse struct {
	name, op     string
	networkScope bool
}

func (s *session) grants(q *question) toolspec.Grants {
	role, err := s.g.DB.ChannelRole(q.mask, q.key)
	if err != nil || role == "ignored" {
		return nil
	}
	policy, err := s.g.DB.ToolPolicy()
	if err != nil {
		return nil
	}
	grants := policy.Grants(role)
	if ops, ok := grants[toolspec.TradingGame.Name]; ok && s.g.Config.TradingNetwork == "" {
		grants[toolspec.TradingGame.Name] = slices.DeleteFunc(ops, func(s string) bool { return s == "scoreboard" })
		if len(grants[toolspec.TradingGame.Name]) == 0 {
			delete(grants, toolspec.TradingGame.Name)
		}
	}
	if !q.ownerVerified || role != "owner" || q.page != nil || !grants.Has(toolspec.HostBash.Name, "") {
		delete(grants, toolspec.HostBash.Name)
		delete(grants, toolspec.HostImage.Name)
	}
	if !grants.Has(toolspec.ReadFeed.Name, "") {
		delete(grants, toolspec.NewsArchive.Name)
	}
	if !s.g.Config.GameJobs {
		delete(grants, toolspec.CreateGame.Name)
		delete(grants, toolspec.GameTask.Name)
	}
	if s.approvedPageAllowed(q, policy) {
		grants[pageAction(*q.page)] = []string{}
	}
	if grants.Has(toolspec.PublishPage.Name, "") || policy.Level(toolspec.PublishPage.Name) == toolspec.Off {
		delete(grants, toolspec.PageRequest.Name)
	}
	if grants.Has(toolspec.RevisePage.Name, "") || policy.Level(toolspec.RevisePage.Name) == toolspec.Off || policy.Level(toolspec.PublishPage.Name) == toolspec.Off {
		delete(grants, toolspec.RevisionRequest.Name)
	}
	return mentionGrants(q.request.Ask.Text, grants)
}
func (s *session) advertiseTools(q *question) {
	if !q.request.Tools {
		return
	}
	grants := s.grants(q)
	if grants == nil {
		grants = toolspec.Grants{}
	}
	q.request.ToolAccess = &grants
	role, _ := s.g.DB.Role(q.mask)
	q.request.OwnerUserTargets = role == "owner"
	q.request.ChannelAdminScopes = role == "owner"
	q.request.NetworkPersonalNotes = true
	q.request.TradingOrderTerms = true
	q.request.HostActions = true
	q.request.HostShell = grants.Has(toolspec.HostBash.Name, "")
	q.request.HistoryPaging = true
	q.request.ChannelContext = true
	q.request.BatchReportClose = true
	q.request.BrowserPages = true
}

type execution struct {
	subject, site              string
	gatewayReply               chan v1.ToolResult
	target                     string
	name                       string
	operation                  string
	start                      time.Time
	done                       bool
	finishStatus, finishDetail string
}

func (s *session) externalCall(q *question, c v1.ToolCall) v1.ToolResult {
	deny := v1.ToolResult{Status: "not_permitted"}
	if len(c.CallID) == 0 || len(c.CallID) > 160 || c.Round < 1 || c.Round > s.roundLimit(q) {
		return deny
	}
	if q.executions == nil {
		q.executions = map[string]execution{}
	}
	ex, exists := q.executions[c.CallID]
	if exists && ex.name != c.Name {
		return deny
	}
	if spec, ok := toolspec.Find(c.Name); !ok || spec.Gateway {
		return deny
	}
	if c.Phase == "finish" && exists {
		if ex.done {
			if c.Status == ex.finishStatus && c.Detail == ex.finishDetail {
				return v1.ToolResult{Status: "ok"}
			}
			return deny
		}
		return s.finishExternalCall(q, ex, c)
	}
	// Authorization can narrow during a request, never widen beyond the
	// original grant. A finish receipt only settles an existing call above.
	if c.Phase != "authorize" || ex.done || q.request.ToolAccess == nil ||
		!q.request.ToolAccess.Has(c.Name, c.Operation) || !s.grants(q).Has(c.Name, c.Operation) {
		return deny
	}
	if q.models != nil && q.models.plan.ReviewPrevious {
		spec, _ := toolspec.Find(c.Name)
		if !spec.AllowsInspection(c.InspectionAction) {
			return deny
		}
	}
	if c.Name == toolspec.RevisePage.Name && (q.revisionCommitted || (q.pasteURL != "" && q.pasteURL != c.Detail) || !s.g.DB.OwnsPage(q.ctx, q.key, c.Detail) || q.page != nil && q.page.Target != c.Detail) {
		return deny
	}
	if c.Name == toolspec.HostImage.Name {
		if c.Agent != "main" || q.models == nil || q.models.plan.ReviewPrevious || !q.request.HostShell || q.request.ToolAccess == nil || !q.request.ToolAccess.Has(c.Name, "") {
			return deny
		}
		if _, active := q.models.agents["main"]; !active {
			return deny
		}
		q.uses = append(q.uses, toolUse{name: toolspec.HostBash.Name})
	}
	if c.Name == toolspec.Files.Name && c.Operation == "generate" && (!q.request.ToolAccess.Has(toolspec.Python.Name, "offline") || !s.grants(q).Has(toolspec.Python.Name, "offline")) {
		return deny
	}
	if c.Name == toolspec.Botbin.Name && c.Operation == "overflow" && (strings.TrimSpace(c.OverflowSample) == "" || len(c.OverflowSample) > 2048 || len(ircformat.Lines(q.request.ReplyNick(), c.OverflowSample, s.limit(q))) > 0) {
		return deny
	}
	// An operation-less request cannot bypass an operation-specific rule.
	spec, _ := toolspec.Find(c.Name)
	if c.Name == toolspec.RevisePage.Name {
		q.knownLinks = append(q.knownLinks, c.Detail)
	}
	if len(spec.Operations) > 0 && c.Operation == "" {
		return deny
	}
	if !exists && len(q.executions) >= s.toolLimit(q) {
		return v1.ToolResult{Status: "tool_limit"}
	}
	if c.Name == toolspec.Image.Name || c.Name == toolspec.Song.Name {
		if exists {
			return deny
		}
		var status string
		var err error
		if c.Name == toolspec.Image.Name {
			status, err = s.g.DB.ReserveImage(q.mask, q.request.ID, c.CallID, time.Now())
		} else {
			status, err = s.g.DB.ReserveSong(q.mask, q.request.ID, time.Now())
		}
		if err != nil {
			return v1.ToolResult{Status: "quota_unavailable"}
		}
		if status != "ok" {
			return v1.ToolResult{Status: status}
		}
	}
	if c.Name == toolspec.Botbin.Name || c.Name == toolspec.PublishPage.Name {
		if q.pasteAttempted {
			return v1.ToolResult{Status: "already_attempted", Data: q.pasteURL}
		}
		q.pasteAttempted = true
	}
	if c.Name == toolspec.Scrimshaw.Name {
		if q.scrimshawAttempted {
			return v1.ToolResult{Status: "already_attempted", Data: q.scrimshawURL}
		}
		q.scrimshawAttempted = true
	}
	if !exists {
		q.stopProgressForTool("") // A model-only update is now stale.
		ex = execution{name: c.Name, operation: c.Operation, start: time.Now(), target: c.Detail, subject: s.progressSubject(q, c.ProgressSubject)}
	}
	if c.Name == toolspec.Page.Name {
		site := s.g.Trace.ChatText(progressPageSite(c.Detail))
		if exists && site != ex.site {
			q.stopProgressForTool(c.CallID)
		}
		ex.site = site
	}
	q.executions[c.CallID] = ex
	u := toolUse{name: c.Name, op: c.Operation}
	q.uses = append(q.uses, u)
	s.activity(q, "tool_start", "Running "+c.Name, state.Event{Tool: c.Name, Outcome: "authorized", Body: s.g.Trace.ChatText(c.Detail), Detail: traceTool(c)})
	if c.Name == toolspec.PublishPage.Name {
		if c.BrowserPage {
			return v1.ToolResult{Status: "ok", Data: "browser"}
		}
		return v1.ToolResult{Status: "ok", Data: "extended"}
	}
	if c.Name == toolspec.Spending.Name {
		return s.usageTool(q, c)
	}
	return v1.ToolResult{Status: "ok"}
}

func (s *session) finishExternalCall(q *question, ex execution, c v1.ToolCall) v1.ToolResult {
	q.stopProgressForTool(c.CallID)
	var links []string
	if c.Status == "ok" {
		switch c.Name {
		case toolspec.Song.Name:
			takes, _, _ := strings.Cut(c.Detail, " | failures: ")
			for _, link := range strings.Fields(takes) {
				if (v1.SongURL(link) || v1.ViewerURL(link)) && !slices.Contains(links, link) {
					links = append(links, link)
				}
			}
		case toolspec.HostImage.Name:
			if !v1.PasteViewerURL(c.Detail) {
				return v1.ToolResult{Status: "receipt_unconfirmed"}
			}
			if !slices.Contains(q.artifactURLs, c.Detail) {
				links = []string{c.Detail}
			}
		case toolspec.Botbin.Name, toolspec.Files.Name:
			if v1.ViewerURL(c.Detail) {
				links = []string{c.Detail}
			}
		case toolspec.Image.Name:
			if v1.ImageURL(c.Detail) {
				links = []string{c.Detail}
			}
		case toolspec.Scrimshaw.Name, toolspec.PublishPage.Name:
			if v1.PageURL(c.Detail) {
				links = []string{c.Detail}
			}
		case toolspec.RevisePage.Name:
			if ex.target == c.Detail && v1.PageURL(c.Detail) {
				links = []string{c.Detail}
			}
		}
	}
	if len(links) > 0 {
		if err := s.g.DB.SaveArtifactReceipts(q.ctx, q.key, q.request.ID, c.Name, links, time.Now()); err != nil {
			return actionError(err)
		}
		newFile := c.Name != toolspec.Files.Name || !slices.Contains(q.artifactURLs, c.Detail)
		for _, link := range links {
			if !slices.Contains(q.artifactURLs, link) {
				q.artifactURLs = append(q.artifactURLs, link)
			}
		}
		switch c.Name {
		case toolspec.Scrimshaw.Name:
			q.scrimshawURL = links[0]
		case toolspec.Botbin.Name, toolspec.PublishPage.Name, toolspec.RevisePage.Name:
			q.pasteURL = links[0]
			q.revisionCommitted = c.Name == toolspec.RevisePage.Name || q.revisionCommitted
		}
		if newFile {
			s.activity(q, "published", "Publication confirmed", state.Event{Tool: c.Name, Outcome: "published", Body: strings.Join(links, " ")})
		}
	}
	if c.Name == toolspec.Image.Name && c.Status != "ok" && c.RoundUsage == nil {
		if err := s.g.DB.ReleaseUnsubmittedImage(q.request.ID, c.CallID); err != nil {
			return v1.ToolResult{Status: "quota_unavailable"}
		}
	}
	if c.Name == toolspec.Scrimshaw.Name && (c.Status == "invalid_scrimshaw_score" || c.Status == "scrimshaw_source_unavailable") {
		q.scrimshawAttempted = false
	}
	if c.Name == toolspec.PublishPage.Name && q.pasteURL == "" {
		// Allow corrected input after a definitive rejection.
		switch c.Status {
		case "page_source_too_large", "invalid_page_html", "page_dependency_requires_public_https",
			"page_dependency_budget_exceeded", "page_dependency_unavailable", "page_budget_exceeded",
			"invalid_page_document_or_dependencies":
			q.pasteAttempted = false
		}
	}
	ex.done, ex.finishStatus, ex.finishDetail = true, c.Status, c.Detail
	q.executions[c.CallID] = ex
	s.activity(q, "tool_result", c.Name+" finished", state.Event{Tool: c.Name, Outcome: s.g.Trace.ChatText(c.Status), Body: s.g.Trace.ChatText(c.Detail), Detail: traceTool(c), DurationMS: time.Since(ex.start).Milliseconds()})
	return v1.ToolResult{Status: "ok"}
}

func traceTool(c v1.ToolCall) string {
	detail := fmt.Sprintf("round=%d call=%s operation=%s", c.Round, c.CallID, c.Operation)
	if u := c.RoundUsage; u != nil {
		detail += fmt.Sprintf(" input=%d cached=%d cache_write=%d output=%d reasoning=%d", u.Input, u.Cached, u.CacheWrite, u.Output, u.Reasoning)
	}
	return detail
}
