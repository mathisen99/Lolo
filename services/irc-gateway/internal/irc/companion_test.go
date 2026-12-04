package irc

import (
	"context"
	"github.com/lrstanley/girc"
	v1 "lolo.local/contracts/v1"
	"strings"
	"testing"
	"time"
)

func TestCompanionPasteKeepsThreeChannelThoughtsAndOneReceipt(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{outgoing: make(chan string, 16), aiOut: make(chan aiPacket, 4)}, "companion")
	s.ready = true
	s.ai = newAI(t.Context())
	for _, n := range []string{"Lolo", "Mira"} {
		if e := s.handle(girc.ParseEvent(":" + n + "!u@host JOIN #room")); e != nil {
			t.Fatal(e)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	q := &question{key: "#room", nick: "Mira", mask: "mira!u@host", room: s.info["#room"], started: time.Now(), ctx: ctx, stop: cancel, request: v1.Request{ID: "companion", Tools: true, Channel: "#room", Ask: v1.Line{Speaker: "Mira"}}}
	q.room.history = s.recentHistory(q.key, "", time.Now(), time.Now())
	s.ai.active[q.request.ID] = q
	s.advertiseTools(q)
	const link = "https://botbin.net/paste/example"
	c := v1.ToolCall{Name: "create_paste", Round: 1, CallID: "paste", Phase: "authorize", Operation: "companion"}
	if r := s.externalCall(q, c); r.Status != "ok" {
		t.Fatal(r)
	}
	c.Phase = "finish"
	c.Status = "ok"
	c.Detail = link
	if r := s.externalCall(q, c); r.Status != "ok" {
		t.Fatal(r)
	}
	s.completeAI(completion{id: q.request.ID, reply: v1.Reply{ID: q.request.ID, Answer: "Use items[::-1] to get a reversed copy.\nThe original list keeps its order.\nThe runnable example is at [" + link + "](" + link + ") (" + link + ")", Summary: "Example attached."}})
	if len(q.lines) != 3 {
		t.Fatal(q.lines)
	}
	var wire []string
	for range 3 {
		s.tickAI(time.Now())
		pkt := <-s.w.aiOut
		wire = append(wire, pkt.line)
		s.writtenAI(pkt.id)
	}
	all := strings.Join(wire, " ")
	if !strings.Contains(all, "items[::-1]") || !strings.Contains(all, "keeps its order") || strings.Count(all, link) != 1 {
		t.Fatal(all)
	}
}
