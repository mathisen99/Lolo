package irc

import (
	"context"
	"encoding/json"
	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
	"strconv"
	"testing"
	"time"
)

func TestChannelPageApproval(t *testing.T) {
	g := fixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	worker := &testWorker{calls: make(chan modelCall, 8)}
	g.Worker = worker
	g.toolRequests = make(chan lookup)
	newFixtureSession := func() *session {
		s := newSession(g, &wire{outgoing: make(chan string, 32), aiOut: make(chan aiPacket, 2)}, "session")
		s.ready = true
		s.ai = newAI(ctx)
		for _, raw := range []string{":Lolo!b@home JOIN #room", ":Mira!i@home JOIN #room", ":Mod!m@home JOIN #room"} {
			if err := s.handle(girc.ParseEvent(raw)); err != nil {
				t.Fatal(err)
			}
		}
		return s
	}
	s := newFixtureSession()
	if _, err := g.DB.Exec("INSERT OR REPLACE INTO users VALUES(?,?,'admin')", g.DB.Network, "mod!m@home"); err != nil {
		t.Fatal(err)
	}
	ask := func(s *session, raw string) *question {
		t.Helper()
		if err := s.handle(girc.ParseEvent(raw)); err != nil {
			t.Fatal(err)
		}
		return s.ai.active[worker.nextCall(t).q.ID]
	}
	tool := func(s *session, q *question, name, phase string, args map[string]string) v1.ToolResult {
		t.Helper()
		a, _ := json.Marshal(args)
		reply := make(chan v1.ToolResult, 1)
		c := v1.ToolCall{RequestID: q.request.ID, Name: name, Round: 1, Phase: phase, CallID: name + strconv.Itoa(len(q.executions)), Arguments: a, BrowserPage: true}
		s.toolLookup(lookup{ctx, c, reply})
		return <-reply
	}
	// Simulate a pre-upgrade override. The verified-role floor still applies.
	if _, err := g.DB.Exec("INSERT INTO tool_policy VALUES(?, 'publish_page', 'normal')", g.DB.Network); err != nil {
		t.Fatal(err)
	}
	q := ask(s, ":Mira!i@home PRIVMSG #room :Lolo build me a color picker")
	if q.request.ToolAccess.Has("publish_page", "") || tool(s, q, "publish_page", "authorize", nil).Status == "ok" {
		t.Fatal("normal speaker could publish directly")
	}
	req := tool(s, q, "request_page_approval", "execute", map[string]string{"brief": "An interactive color picker"})
	if req.Status != "ok" {
		t.Fatal(req)
	}
	id := req.Data.(map[string]string)["id"]
	s.finish(q)
	// A new connection has only the persisted approval record and the verified roster.
	s = newFixtureSession()
	mod := ask(s, ":Mod!m@home PRIVMSG #room :Lolo approve the color picker request")
	args := map[string]string{"id": id, "decision": "approve"}
	if r := tool(s, mod, "review_page_request", "execute", args); r.Status != "ok" {
		t.Fatal(r)
	}
	if r := tool(s, mod, "review_page_request", "execute", args); r.Status != "no_pending_request" {
		t.Fatal(r)
	}
	s.finish(mod)
	s = newFixtureSession()
	s.resumePages(time.Now())
	build := s.ai.active[worker.nextCall(t).q.ID]
	if build == nil || build.mask != "mira!i@home" || build.request.Facts.ApprovedPage != "An interactive color picker" || !build.request.ToolAccess.Has("publish_page", "") || build.request.ToolAccess.Has(toolspec.HostBash.Name, "") {
		t.Fatalf("invalid approved build: %#v", build)
	}
	var person string
	if err := g.DB.QueryRow("SELECT person FROM billing_requests WHERE id=?", build.request.ID).Scan(&person); err != nil || person != g.DB.MemoryPerson("billing", build.mask) {
		t.Fatal("wrong billing identity", err)
	}
	if r := tool(s, build, "publish_page", "authorize", nil); r.Status != "ok" || r.Data != "browser" {
		t.Fatal(r)
	}
	if r := tool(s, build, "publish_page", "authorize", nil); r.Status != "already_attempted" {
		t.Fatal(r)
	}
	const link = "https://botbin.net/site/aB0012cD3456"
	var publishCall string
	for id, ex := range build.executions {
		if ex.name == "publish_page" {
			publishCall = id
		}
	}
	done := s.externalCall(build, v1.ToolCall{CallID: publishCall, Name: "publish_page", Phase: "finish", Round: 1, Status: "ok", Detail: link})
	if done.Status != "ok" {
		t.Fatal(done)
	}
	s.completeAI(completion{id: build.request.ID, reply: v1.Reply{ID: build.request.ID, Answer: link}})
	s.tickAI(time.Now())
	select {
	case packet := <-s.w.aiOut:
		if packet.line != "PRIVMSG #room :Mira: "+link {
			t.Fatal(packet.line)
		}
		s.writtenAI(packet.id)
	default:
		t.Fatal("no link delivered to original requester")
	}
	var status string
	if err := g.DB.QueryRow("SELECT status FROM page_requests WHERE build=?", build.request.ID).Scan(&status); err != nil || status != "published" {
		t.Fatal(status, err)
	}
	s = newFixtureSession()
	s.resumePages(time.Now())
	if len(s.ai.active) != 0 {
		t.Fatal("restart duplicated approved build")
	}
}

func TestPageRequestExpiryAndDecline(t *testing.T) {
	g := fixture(t)
	now := time.Now()
	ctx := t.Context()
	p := state.PageRequest{Channel: "#a", Room: "#a", Requester: "m!u@h", Nick: "M", Question: "Lolo create a game", Brief: "game"}
	_, err := g.DB.Exec("INSERT INTO users VALUES(?,?,'owner')", g.DB.Network, "boss!i@h")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		origin string
		at     time.Time
	}{{"expired", now.Add(-24 * time.Hour)}, {"declined", now}} {
		id, _, err := g.DB.RequestPage(ctx, p, tc.origin, tc.at)
		if err != nil {
			t.Fatal(err)
		}
		p.ID = id
		if _, err = g.DB.PendingPage("#other", id, now); err == nil {
			t.Fatal("cross-room approval")
		}
		if err = g.DB.DecidePage(p, "m!u@h", "approve", now); err == nil {
			t.Fatal("self approval")
		}
		if tc.origin == "expired" {
			if err = g.DB.DecidePage(p, "boss!i@h", "approve", now); err == nil {
				t.Fatal("expired request approved")
			}
			continue
		}
		if err = g.DB.DecidePage(p, "boss!i@h", "decline", now); err != nil {
			t.Fatal(err)
		}
		if err = g.DB.DecidePage(p, "boss!i@h", "approve", now); err == nil {
			t.Fatal("declined request revived")
		}
	}
}
