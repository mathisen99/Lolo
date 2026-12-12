package irc

import (
	"encoding/json"
	"errors"
	"fmt"
	"lolo.local/contracts/modelpolicy"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
	"slices"
	"strings"
	"time"
)

type questionModels struct {
	plan     modelpolicy.Plan
	explicit []modelpolicy.Profile
	agents   map[string]int
	launches int
}

func (s *session) toolLimit(q *question) int {
	if q.models != nil {
		return v1.ToolLimit(q.models.plan.Limits)
	}
	return v1.MaxTools
}
func (s *session) roundLimit(q *question) int {
	if q.models != nil {
		return v1.RoundLimit(q.models.plan.Limits)
	}
	return v1.MaxToolRounds
}
func (s *session) modelPhase(q *question, c v1.ToolCall) v1.ToolResult {
	bad := v1.ToolResult{Status: "invalid_arguments"}
	if q.request.ModelDefault == nil {
		return bad
	}
	role, err := s.g.DB.Role(q.mask)
	if err != nil || role == "ignored" {
		return v1.ToolResult{Status: "not_permitted"}
	}
	switch c.Phase {
	case "model_route":
		if q.models != nil {
			return bad
		}
		var route modelpolicy.Route
		if json.Unmarshal(c.Arguments, &route) != nil {
			return bad
		}
		p := *q.request.ModelDefault
		limits := modelpolicy.QuestionLimits(role == "owner", route.Limits)
		var grant int64
		if route.Main.Model != "" || route.Main.Effort != "" {
			if route.Main.Model != "" {
				p.Model = route.Main.Model
				if p.Model != q.request.ModelDefault.Model {
					p.Effort = "medium"
				}
			}
			if route.Main.Effort != "" {
				p.Effort = route.Main.Effort
			}
		} else {
			gs, err := s.g.DB.ModelGrants(q.mask)
			if err != nil {
				return v1.ToolResult{Status: "unavailable"}
			}
			for _, g := range gs {
				if g.Automatic && g.Remaining > 0 {
					p = g.Profile
					grant = g.ID
					break
				}
			}
		}
		plan := modelpolicy.Plan{Main: p, Limits: limits, ReviewPrevious: route.ReviewPrevious}
		register := func(p modelpolicy.Profile, defaultRoot bool, grant int64) error {
			return s.g.DB.RegisterAgent(q.request.ID, q.mask, modelpolicy.Launch{Agent: "main", Profile: p}, defaultRoot, grant)
		}
		err = register(p, p == *q.request.ModelDefault, grant)
		if errors.Is(err, state.ErrDenied) || errors.Is(err, state.ErrInvalidRule) {
			plan.Notice = "The requested model or reasoning level is unsupported or requires owner approval. Explain the declined selection to the asker."
			plan.Main = modelpolicy.Helper()
			err = register(plan.Main, false, 0)
		}
		if err != nil {
			return v1.ToolResult{Status: "unavailable"}
		}
		if plan.ReviewPrevious && q.request.ToolAccess != nil {
			local := toolspec.ReviewGrants(*q.request.ToolAccess)
			q.request.ToolAccess = &local
		}
		modelDeclined := plan.Notice != ""
		if !modelDeclined && q.page == nil && q.request.ChannelContext && route.ReplyMessage != "" {
			if nick := s.messageAuthor(q, route.ReplyMessage); nick != "" {
				route.ReplyTo = nick
			}
		}
		if !modelDeclined && q.page == nil && route.ReplyTo != "" {
			s.selectRecipient(q, &plan, route.ReplyTo)
		}
		q.models = &questionModels{plan: plan, explicit: route.Children, agents: map[string]int{"main": 0}}
		if !q.started.IsZero() {
			q.request.Deadline = q.started.Add(time.Duration(limits.Seconds) * time.Second).UnixMilli()
		}
		origin := "question default"
		if route.Main.Model != "" || route.Main.Effort != "" {
			origin = "request override"
		} else if grant != 0 {
			origin = "automatic grant"
		}
		if modelDeclined {
			origin = "declined selection"
		}
		s.activity(q, "model_selected", "Selected main answer model", state.Event{Detail: origin + " · chosen " + plan.Main.Model + " / " + plan.Main.Effort + " · requested " + s.g.Trace.ChatText(route.Main.Model) + " / " + s.g.Trace.ChatText(route.Main.Effort), Outcome: "authorized"})
		return v1.ToolResult{Status: "ok", Data: plan}
	case "model_launch":
		m := q.models
		if m == nil || !s.grants(q).Has(toolspec.Delegate.Name, "") {
			return v1.ToolResult{Status: "not_permitted"}
		}
		var l modelpolicy.Launch
		if json.Unmarshal(c.Arguments, &l) != nil || slices.Contains([]string{"", "main", "progress", "router", "explanation"}, l.Agent) || len(l.Agent) > 128 || !l.Profile.Valid() {
			return bad
		}
		depth, ok := m.agents[l.Parent]
		_, dup := m.agents[l.Agent]
		if !ok || dup || depth >= m.plan.Limits.Depth || m.launches >= m.plan.Limits.Children || (role != "owner" && (depth > 0 || m.launches >= 2)) {
			return v1.ToolResult{Status: "agent_limit"}
		}
		if role != "owner" && l.Profile.Model != modelpolicy.Luna && !slices.Contains(m.explicit, l.Profile) {
			return v1.ToolResult{Status: "explicit_model_request_required"}
		}
		if err = s.g.DB.RegisterAgent(q.request.ID, q.mask, l, false, 0); err != nil {
			return v1.ToolResult{Status: "model_not_authorized"}
		}
		m.launches++
		m.agents[l.Agent] = depth + 1
		s.activity(q, "agent_start", "Started research agent", state.Event{Detail: fmt.Sprintf("agent=%s parent=%s model=%s effort=%s", l.Agent, l.Parent, l.Profile.Model, l.Profile.Effort), Outcome: "authorized"})
		return v1.ToolResult{Status: "ok"}
	case "model_explain":
		if q.models == nil {
			return bad
		}
		l := modelpolicy.Launch{Agent: "explanation", Parent: "main", Profile: modelpolicy.Helper()}
		if err := s.g.DB.RegisterAgent(q.request.ID, q.mask, l, false, 0); err != nil {
			return v1.ToolResult{Status: "unavailable"}
		}
		q.models.agents[l.Agent] = 1
		return v1.ToolResult{Status: "ok"}
	case "model_finish":
		if q.models == nil || (c.Status != "completed" && c.Status != "failed") {
			return bad
		}
		if _, ok := q.models.agents[c.Agent]; !ok {
			return bad
		}
		if err = s.g.DB.FinishAgent(q.request.ID, c.Agent, c.Status); err != nil {
			return v1.ToolResult{Status: "unavailable"}
		}
		delete(q.models.agents, c.Agent)
		if c.Agent == "main" {
			q.stopProgressForTool("")
		}
		s.activity(q, "agent_finish", "Model execution finished", state.Event{Detail: strings.TrimSpace(c.Agent + " " + s.g.Trace.ChatText(c.Detail)), Outcome: c.Status})
		return v1.ToolResult{Status: "ok"}
	}
	return bad
}
func (s *session) modelTool(q *question, name string, a map[string]string) v1.ToolResult {
	role, err := s.g.DB.Role(q.mask)
	if err != nil {
		return actionError(err)
	}
	scope, target := s.preferenceTarget(q, a["nick"])
	if scope == "others" && role == "owner" {
		q.usedOwnerTarget = true
	}
	if scope == "others" && role != "owner" {
		return v1.ToolResult{Status: "not_permitted"}
	}
	if target == "" {
		return v1.ToolResult{Status: "identity_unavailable"}
	}
	if name == toolspec.ModelSettings.Name {
		if role != "owner" {
			return v1.ToolResult{Status: "not_permitted"}
		}
		if a["action"] == "default" && a["nick"] == "" {
			target = ""
		} else if a["nick"] == "" {
			return v1.ToolResult{Status: "target_required"}
		}
		p := modelpolicy.Profile{Model: a["model"], Effort: a["effort"]}
		if p.Effort == "" {
			p.Effort = "medium"
		}
		err = s.g.DB.ModelChange(state.Actor{Mask: q.mask}, target, a["action"], p, a["questions"], a["mode"])
		if err != nil {
			return actionError(err)
		}
		return v1.ToolResult{Status: "ok", Data: a}
	}
	d, err := s.g.DB.ModelDefault()
	if err != nil {
		return actionError(err)
	}
	grants, err := s.g.DB.ModelGrants(target)
	if err != nil {
		return actionError(err)
	}
	id, agents, err := s.g.DB.AgentReport(q.request.Channel, q.request.ID, a["answer"], target)
	if err != nil {
		return v1.ToolResult{Status: "answer_unavailable"}
	}
	return v1.ToolResult{Status: "ok", Data: map[string]any{"default": d, "question": id, "agents": agents, "grants": grants, "supported_models": []string{modelpolicy.Sol, modelpolicy.Astra, modelpolicy.Astra63, modelpolicy.Luna, modelpolicy.Terra}}}
}
