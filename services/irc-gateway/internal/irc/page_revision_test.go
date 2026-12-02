package irc

import (
	"context"
	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"testing"
	"time"
)

func TestRevisionApprovalIsBoundToPageAndChannel(t *testing.T) {
	const first = "https://botbin.net/site/aB0012cD3456"
	const second = "https://botbin.net/site/bC0012cD3456"
	g := fixture(t)
	ctx := context.Background()
	s := newSession(g, &wire{outgoing: make(chan string, 20)}, "revision")
	s.ready = true
	s.ai = newAI(ctx)
	for _, n := range []string{"Lolo", "Mira", "Mod"} {
		if e := s.handle(girc.ParseEvent(":" + n + "!u@home JOIN #room")); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := g.DB.Exec("INSERT OR REPLACE INTO users VALUES(?,?,'admin')", g.DB.Network, "mod!u@home"); e != nil {
		t.Fatal(e)
	}
	for _, u := range []string{first, second} {
		if _, e := g.DB.Exec("INSERT INTO page_receipts VALUES(?,?,?,?,?)", g.DB.Network, "#room", u, u, time.Now().UnixMilli()); e != nil {
			t.Fatal(e)
		}
	}
	q := &question{key: "#room", mask: "mira!u@home", nick: "Mira", ctx: ctx, room: s.info["#room"], request: v1.Request{ID: "revision", Tools: true, Channel: "#room"}}
	s.advertiseTools(q)
	if q.request.ToolAccess.Has(toolspec.RevisePage.Name, "") {
		t.Fatal("normal user got direct editing")
	}
	if g.DB.OwnsPage(ctx, "#other", first) {
		t.Fatal("page escaped room")
	}
	r := modelChoice(t, s, "#room", q.mask, toolspec.RevisionRequest.Name, map[string]string{"url": first, "brief": "Use larger type"})
	if r.Status != "ok" {
		t.Fatal(r)
	}
	id := r.Data.(map[string]string)["id"]
	if r := modelChoice(t, s, "#room", "mod!u@home", toolspec.PageReview.Name, map[string]string{"id": id, "decision": "approve"}); r.Status != "ok" {
		t.Fatal(r)
	}
	pages, e := g.DB.ApprovedPages(time.Now())
	if e != nil || len(pages) != 1 || pages[0].Target != first {
		t.Fatal(pages, e)
	}
	q.page = &pages[0]
	if e = g.DB.StartPageBuild(*q.page, q.request.ID, time.Now()); e != nil {
		t.Fatal(e)
	}
	s.advertiseTools(q)
	if !q.request.ToolAccess.Has(toolspec.RevisePage.Name, "") || q.request.ToolAccess.Has(toolspec.PublishPage.Name, "") {
		t.Fatal(*q.request.ToolAccess)
	}
	call := v1.ToolCall{CallID: "open", Name: toolspec.RevisePage.Name, Phase: "authorize", Round: 1, Detail: second}
	if s.externalCall(q, call).Status == "ok" {
		t.Fatal("approved a different page")
	}
	call.Detail = first
	if s.externalCall(q, call).Status != "ok" || !s.current(q) {
		t.Fatal("approved requester cannot finish")
	}
	call.Phase = "finish"
	call.Status = "ok"
	if s.externalCall(q, call).Status != "ok" || q.pasteURL != first {
		t.Fatal("missing original URL")
	}
	call.CallID = "again"
	call.Phase = "authorize"
	if s.externalCall(q, call).Status == "ok" {
		t.Fatal("reused approval")
	}
}
