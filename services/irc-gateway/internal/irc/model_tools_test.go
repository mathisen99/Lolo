package irc

import (
	"context"
	"encoding/json"
	"lolo.local/contracts/modelpolicy"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
	"testing"
	"time"
)

func TestQuestionModelPolicyAndLifetimeLimits(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{}, "test")
	d := modelpolicy.Profile{Model: modelpolicy.Astra63, Effort: "medium"}
	q := &question{mask: "reader!u@host", nick: "reader", key: "#room", ctx: context.Background(), request: v1.Request{ID: "root", Channel: "#room", Tools: true, ModelDefault: &d}}
	if err := g.DB.BillRequest(q.request.ID, q.mask, "#room", time.Now()); err != nil {
		t.Fatal(err)
	}
	s.advertiseTools(q)
	phase := func(name string, args any) v1.ToolResult {
		b, _ := json.Marshal(args)
		return s.modelPhase(q, v1.ToolCall{Phase: name, Arguments: b})
	}
	result := phase("model_route", modelpolicy.Route{Limits: modelpolicy.Limits{Children: 99, Depth: 5, Output: 50000}})
	if result.Status != "ok" || q.models.plan.Main != d || q.models.plan.Limits != modelpolicy.OrdinaryLimits() {
		t.Fatal(result)
	}
	launch := func(id, parent string, p modelpolicy.Profile) string {
		return phase("model_launch", modelpolicy.Launch{Agent: id, Parent: parent, Profile: p}).Status
	}
	if got := launch("expensive", "main", d); got != "explicit_model_request_required" {
		t.Fatal(got)
	}
	q.models.explicit = []modelpolicy.Profile{d}
	if got := launch("denied", "main", d); got != "model_not_authorized" {
		t.Fatal(got)
	}
	p := modelpolicy.Helper()
	if got := launch("first", "main", p); got != "ok" {
		t.Fatal(got)
	}
	if got := launch("nested", "first", p); got != "agent_limit" {
		t.Fatal(got)
	}
	done := s.modelPhase(q, v1.ToolCall{Phase: "model_finish", Agent: "first", Status: "failed"})
	if done.Status != "ok" {
		t.Fatal(done)
	}
	if got := launch("second", "main", p); got != "ok" {
		t.Fatal(got)
	}
	if got := launch("third", "main", p); got != "agent_limit" {
		t.Fatal(got)
	}
	access := toolspec.ResearchGrants(*q.request.ToolAccess, false)
	if access.Has(toolspec.Delegate.Name, "") || access.Has(toolspec.Botbin.Name, "") || access.Has(toolspec.Python.Name, "network") || !access.Has(toolspec.Python.Name, "offline") {
		t.Fatal(access)
	}
}

func TestOwnerNestingAndAutomaticAllowance(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{}, "test")
	owner := state.Actor{Mask: "owner!u@fixture"}
	if _, err := g.DB.Exec("INSERT INTO users VALUES(?,?,'owner')", g.DB.Network, owner.Mask); err != nil {
		t.Fatal(err)
	}
	d := modelpolicy.Default()
	newQuestion := func(id, mask string) *question {
		q := &question{mask: mask, nick: "reader", key: "#fixture", ctx: context.Background(), request: v1.Request{ID: id, Channel: "#fixture", Tools: true, ModelDefault: &d, OwnerBudget: mask == owner.Mask}}
		if err := g.DB.BillRequest(id, mask, "#fixture", time.Now()); err != nil {
			t.Fatal(err)
		}
		s.advertiseTools(q)
		return q
	}
	phase := func(q *question, name string, args any) v1.ToolResult {
		b, _ := json.Marshal(args)
		return s.modelPhase(q, v1.ToolCall{Phase: name, Arguments: b})
	}
	q := newQuestion("team", owner.Mask)
	limits := modelpolicy.Limits{Children: 5, Depth: 3, Seconds: 480, Output: 16000}
	if r := phase(q, "model_route", modelpolicy.Route{Limits: limits}); r.Status != "ok" || q.models.plan.Limits != modelpolicy.QuestionLimits(true, limits) {
		t.Fatal(r)
	}
	for _, l := range []modelpolicy.Launch{{Agent: "one", Parent: "main", Profile: d}, {Agent: "two", Parent: "one", Profile: modelpolicy.Helper()}, {Agent: "three", Parent: "two", Profile: d}} {
		if r := phase(q, "model_launch", l); r.Status != "ok" {
			t.Fatal(r)
		}
	}
	mask := "reader!u@fixture"
	p := modelpolicy.Profile{Model: modelpolicy.Astra, Effort: "high"}
	if err := g.DB.ModelChange(owner, mask, "grant", p, "1", "auto"); err != nil {
		t.Fatal(err)
	}
	normal := newQuestion("automatic", mask)
	if r := phase(normal, "model_route", modelpolicy.Route{}); r.Status != "ok" || normal.models.plan.Main != p {
		t.Fatal(r)
	}
	event := v1.MeterEvent{RequestID: "automatic", Agent: "main", ID: "provider", Model: p.Model, Effort: p.Effort, Kind: "openai.chat", Phase: "begin"}
	if err := g.DB.Meter(event); err != nil {
		t.Fatal(err)
	}
	event.Phase = "finish"
	event.Status = "unknown"
	if err := g.DB.Meter(event); err != nil {
		t.Fatal(err)
	}
	next := newQuestion("later", mask)
	if r := phase(next, "model_route", modelpolicy.Route{}); r.Status != "ok" || next.models.plan.Main != d {
		t.Fatal(r)
	}
	grants, err := g.DB.ModelGrants(mask)
	if err != nil || len(grants) != 1 || grants[0].Uncertain != 1 || grants[0].Remaining != 0 {
		t.Fatal(grants, err)
	}
}
