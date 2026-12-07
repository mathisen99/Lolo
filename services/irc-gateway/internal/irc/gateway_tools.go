package irc

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/hostops"
	"lolo.local/irc-gateway/internal/state"
)

// The worker supplies structured arguments. Derive the actual operation and permissions
// here from the authoritative live session, never from an operation claimed by the model.
func (s *session) executeGateway(j toolJob) {
	c, q := j.call, j.q
	spec, ok := toolspec.Find(c.Name)
	if !ok || !spec.Gateway || q.request.ToolAccess == nil || c.CallID == "" || len(c.CallID) > 160 || c.Round < 1 || c.Round > s.roundLimit(q) {
		s.toolDone(j, v1.ToolResult{Status: "not_permitted"})
		return
	}
	var a map[string]string
	if err := json.Unmarshal(c.Arguments, &a); err != nil || a == nil {
		s.toolDone(j, v1.ToolResult{Status: "invalid_arguments"})
		return
	}
	if result := s.selectUserTarget(&j, a); result.Status != "" {
		s.toolDone(j, result)
		return
	}
	if c.Name == toolspec.History.Name {
		_, paged := a["view"]
		if !paged {
			spec = toolspec.LegacyHistory
		}
	}
	if q.models != nil && q.models.plan.ReviewPrevious && !spec.AllowsInspection(a["action"]) {
		s.toolDone(j, v1.ToolResult{Status: "inspection_only"})
		return
	}
	if c.Name == toolspec.CreateGame.Name && q.request.ChannelContext {
		if _, ok := a["images"]; ok {
			spec = toolspec.GameWithImages
		}
	}
	if c.Name == toolspec.TradingGame.Name && len(a) == len(toolspec.BasicTradingGame.Fields) {
		spec = toolspec.BasicTradingGame
	}
	fields := spec.Fields
	if c.Name == toolspec.RoleChange.Name && q.request.ChannelAdminScopes {
		if _, supplied := a["scope"]; supplied {
			fields = toolspec.ScopedRoleChange.Fields
		}
	}
	if c.Name == toolspec.Notes.Name && q.request.NetworkPersonalNotes {
		if _, ok := a["channel"]; ok {
			fields = toolspec.NetworkNotes.Fields
		}
	}
	if c.Name == toolspec.HostBash.Name {
		// Stable gateway wire contract, also used by already-deployed workers.
		fields = map[string]string{"action": "", "input": ""}
	}
	if len(a) != len(fields) {
		s.toolDone(j, v1.ToolResult{Status: "invalid_arguments"})
		return
	}
	for k := range fields {
		v, ok := a[k]
		limit, forbidden := 350, "\r\n\x00"
		if (c.Name == toolspec.NewsArchive.Name || c.Name == toolspec.ReadFeed.Name || c.Name == toolspec.FeedWatches.Name) && k == "source" {
			limit = 2048
		}
		if c.Name == toolspec.NewsArchive.Name && k == "query" {
			limit = 512
		}
		if c.Name == toolspec.CreateGame.Name && k == "brief" {
			limit = toolspec.GameBriefLimit
		}
		if c.Name == toolspec.CreateGame.Name && k == "images" {
			limit = 4096
		}
		if c.Name == toolspec.HostBash.Name && k == "input" {
			switch a["action"] {
			case "diagnostics":
				limit, forbidden = 4096, "\x00"
			case "shell":
				limit, forbidden = hostops.MaxShellBytes, "\x00"
			}
		}
		if !ok || len(v) > limit || strings.ContainsAny(v, forbidden) {
			s.toolDone(j, v1.ToolResult{Status: "invalid_arguments"})
			return
		}
	}
	op, preferenceTarget := "", ""
	logAction := ""
	switch c.Name {
	case toolspec.HostBash.Name:
		if !slices.Contains(toolspec.HostShell.Choices["action"], a["action"]) {
			s.toolDone(j, v1.ToolResult{Status: "invalid_arguments"})
			return
		}
		logAction = a["action"]
	case toolspec.MarketData.Name, toolspec.TradingGame.Name, toolspec.FeedWatches.Name, toolspec.Notes.Name, toolspec.ChannelRules.Name, toolspec.PageStatus.Name, toolspec.Reports.Name, toolspec.Reminders.Name:
		op = a["action"]
	case toolspec.Preferences.Name:
		op, preferenceTarget = s.preferenceTarget(q, a["nick"])
	case toolspec.History.Name:
		op = a["scope"]
	case toolspec.Room.Name:
		op = "list"
		if a["nick"] != "" {
			op = "member"
		}
	case toolspec.Whois.Name:
		op = "network"
		if _, present := s.members[q.key][s.fold(a["nick"])]; present {
			op = "channel"
		}
	}
	if (len(spec.Operations) > 0 && op == "") || !q.request.ToolAccess.Has(c.Name, op) || !s.grants(q).Has(c.Name, op) {
		s.toolDone(j, v1.ToolResult{Status: "not_permitted"})
		return
	}
	if q.executions == nil {
		q.executions = map[string]execution{}
	}
	if _, dup := q.executions[c.CallID]; dup || len(q.executions) >= s.toolLimit(q) {
		s.toolDone(j, v1.ToolResult{Status: "duplicate_or_limit"})
		return
	}
	use := toolUse{name: c.Name, op: op, networkScope: c.Name == toolspec.Notes.Name && a["scope"] != "channel"}
	if use.networkScope {
		networkRole, err := s.g.DB.Role(q.mask)
		policy, pe := s.g.DB.ToolPolicy()
		if err != nil || pe != nil || !policy.Allows(networkRole, c.Name, op) {
			s.toolDone(j, v1.ToolResult{Status: "not_permitted"})
			return
		}
	}
	q.uses = append(q.uses, use)
	if logAction == "" {
		logAction = op
	}
	q.stopProgressForTool("")
	q.executions[c.CallID] = execution{name: c.Name, operation: logAction, start: j.start, gatewayReply: j.reply, subject: s.progressSubject(q, c.ProgressSubject)}
	detail := fmt.Sprintf("round=%d call=%s operation=%s", c.Round, c.CallID, logAction)
	if c.Name == toolspec.RoleChange.Name {
		switch scope := roleScope(a); scope {
		case "channel", "network", "only_channel":
			detail += " role_scope=" + scope
		}
	}
	if j.target.mask != "" {
		detail += " owner_target=true"
	}
	s.activity(q, "tool_start", "Running "+c.Name, state.Event{Tool: c.Name, Detail: detail, Outcome: "authorized"})
	switch c.Name {
	case toolspec.MarketData.Name:
		s.marketLookup(j, a)
	case toolspec.TradingGame.Name:
		s.paperTrade(j, a)
	case toolspec.NewsArchive.Name:
		s.newsTool(j, a)
	case toolspec.ReadFeed.Name, toolspec.FeedWatches.Name:
		s.feedTool(j, a)
	case toolspec.AddressReply.Name:
		s.toolDone(j, s.addressReply(q, a["message_id"]))
	case toolspec.CreateGame.Name:
		if len(strings.Fields(a["images"])) != len(c.GameImages) || !v1.ValidGameImages(c.GameImages) {
			s.toolDone(j, v1.ToolResult{Status: "invalid_game_images"})
			return
		}
		s.toolDone(j, s.createGame(j, a["brief"], a["soundtrack"]))
	case toolspec.GameTask.Name:
		s.toolDone(j, s.gameTask(j, a["number"]))
	case toolspec.RevisionRequest.Name:
		s.toolDone(j, s.requestPage(j, a["brief"], a["url"]))
	case toolspec.Notes.Name:
		s.toolDone(j, s.manageNotes(j, a))
	case toolspec.ChannelRules.Name:
		s.toolDone(j, s.channelRules(j, a))
	case toolspec.PageStatus.Name:
		s.toolDone(j, s.pageStatus(j, a))
	case toolspec.PageRequest.Name:
		s.toolDone(j, s.requestPage(j, a["brief"]))
	case toolspec.PageReview.Name:
		s.toolDone(j, s.reviewPage(j, a["id"], a["decision"]))
	case toolspec.HostBash.Name:
		s.hostTool(j, a)
	case toolspec.ReplyProtection.Name:
		s.toolDone(j, s.replyProtection(q, a))
	case toolspec.ModelSettings.Name, toolspec.ModelInfo.Name:
		s.toolDone(j, s.modelTool(q, c.Name, a))
	case toolspec.Reminders.Name:
		s.toolDone(j, s.manageReminders(j, a))
	case toolspec.Reports.Name:
		s.toolDone(j, s.reports(j, a))
	case toolspec.Preferences.Name:
		s.toolDone(j, s.preferences(j, a, preferenceTarget))
	case toolspec.IgnoreList.Name:
		nicks, next, err := s.g.DB.IgnoredNicks(j.ctx, s.fold(a["after"]))
		if err != nil {
			s.toolDone(j, v1.ToolResult{Status: "unavailable"})
			return
		}
		for i, n := range nicks {
			nicks[i] = s.displayName(q.key, n)
		}
		s.toolDone(j, v1.ToolResult{Status: "ok", Count: len(nicks), Data: map[string]any{"network": s.network(), "nicks": nicks, "next_after": next}})
	case toolspec.ChannelChange.Name:
		s.changeChannel(j, a)
	case toolspec.RoleChange.Name:
		s.toolDone(j, s.changeRole(q, a))
	case toolspec.PolicyList.Name, toolspec.PolicyChange.Name:
		s.toolDone(j, s.managePolicy(q, c.Name, a))
	default:
		s.readGateway(j, a)
	}
}
