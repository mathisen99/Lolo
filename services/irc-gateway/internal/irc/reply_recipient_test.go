package irc

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/modelpolicy"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func TestVerifiedRecipientScopeAndHistory(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{outgoing: make(chan string, 16)}, "test")
	s.ready = true
	for _, raw := range []string{":Lolo!u@irc JOIN #here", ":Alice!a@host JOIN #here", ":RoG!r@host JOIN #here", ":Lolo!u@irc JOIN #else", ":Visitor!i@host JOIN #else"} {
		if err := s.handle(girc.ParseEvent(raw)); err != nil {
			t.Fatal(err)
		}
	}
	const asker, recipient = "alice!a@host", "rog!r@host"
	q := &question{ctx: context.Background(), nick: "Alice", mask: asker, key: "#here", room: s.info["#here"], membersAtAsk: maps.Clone(s.members["#here"]), request: v1.Request{ID: "ask", Ask: v1.Line{MessageID: "a", Speaker: "Alice", Text: "Lolo, tell rog about Windows."}}}
	if got := s.mentionedMembers(q); len(got) != 1 || got[0] != "RoG" {
		t.Fatal("named channel peers", got)
	}
	if err := g.DB.SetPreference(q.ctx, recipient, recipient, "language", "English"); err != nil {
		t.Fatal(err)
	}
	for _, nick := range []string{"Visitor", "Lolo", "#else", "missing"} {
		var p modelpolicy.Plan
		s.selectRecipient(q, &p, nick)
		if p.ReplyTo != "" || p.Notice == "" {
			t.Fatal(nick, p)
		}
	}
	var p modelpolicy.Plan
	s.selectRecipient(q, &p, "ROG")
	if p.ReplyTo != "RoG" || p.RecipientPreferences["language"] != "English" || q.mask != asker || q.request.Ask.Speaker != "Alice" || !s.current(q) {
		t.Fatal(p)
	}
	q.outboundID = "reply"
	now := time.Now()
	l := s.outgoingMemory(q, "RoG: Try this.", now)
	if l.AddressedTo != "RoG" || l.Text != "Try this." || l.ReplyTo != "a" || l.RecipientPerson != g.DB.MemoryPerson("#here", recipient) {
		t.Fatal(l)
	}
	s.remember("#here", "lolo", "", now, l)
	if _, ok := g.DB.Parent("#here", l.MessageID); !ok {
		t.Fatal("missing reply")
	}
	s.members["#here"]["rog"] = "rog!different@host"
	if len(s.mentionedMembers(q)) != 0 {
		t.Fatal("nick replacement appeared in routing context")
	}
	if s.current(q) {
		t.Fatal("nick replacement inherited the reply")
	}
	var stale modelpolicy.Plan
	s.selectRecipient(q, &stale, "RoG")
	if stale.ReplyTo != "" || stale.Notice == "" || !stale.RecipientUnresolved {
		t.Fatal("stale identity", stale)
	}
	if _, err := g.DB.Exec("INSERT INTO users VALUES(?,?,'owner')", g.DB.Network, asker); err != nil {
		t.Fatal(err)
	}
	if err := g.DB.SetRole(state.Actor{Mask: asker}, recipient, "ignored"); err != nil {
		t.Fatal(err)
	}
	if _, ok := g.DB.Parent("#here", l.MessageID); !ok {
		t.Fatal("ignore erased a public reply")
	}
	s.members["#here"]["rog"] = recipient
	if !s.current(q) {
		t.Fatal("an eligible asker could not address a channel member")
	}
}

func TestUndecidedMentionNeverEmitsProgress(t *testing.T) {
	g := fixture(t)
	w := &progressWorker{testWorker: &testWorker{calls: make(chan modelCall, 1)}, notes: make(chan v1.ProgressRequest, 1), output: make(chan string, 1)}
	g.Worker = w
	g.toolRequests = make(chan lookup)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := newSession(g, &wire{outgoing: make(chan string, 8), aiOut: make(chan aiPacket, 8)}, "test")
	s.ai = newAI(ctx)
	s.ready = true
	for _, raw := range []string{":Lolo!u@host JOIN #here", ":User!i@host PRIVMSG #here :AnotherNick, have you met Lolo?"} {
		if err := s.handle(girc.ParseEvent(raw)); err != nil {
			t.Fatal(err)
		}
	}
	var c modelCall
	select {
	case c = <-w.calls:
	case <-time.After(2 * time.Second):
		t.Fatal("missing model request")
	}
	q := s.ai.active["#here"]
	for _, queued := range []bool{true, false} {
		s.tickProgress(q, q.started.Add(time.Minute), queued)
	}
	if q.progress.ctx != nil {
		t.Fatal("progress scheduled before participation was known")
	}
	c.answer <- v1.Reply{Silent: true}
	s.completeAI(<-s.ai.events)
	s.tickAI(time.Now())
	if len(s.ai.active) != 0 || len(w.notes) != 0 || len(s.w.aiOut) != 0 || len(q.lines) != 0 {
		t.Fatal("silent turn generated public output")
	}
}

func TestResolveArchivedRecipientAfterRouting(t *testing.T) {
	s := newSession(fixture(t), &wire{outgoing: make(chan string, 8)}, "test")
	s.ready = true
	for _, line := range []string{":Lolo!u@irc JOIN #room", ":Tester!u@irc JOIN #room", ":Julia!j@irc JOIN #room"} {
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	q := &question{ctx: t.Context(), key: "#room", nick: "Tester", mask: "tester!u@irc", membersAtAsk: maps.Clone(s.members["#room"]), request: v1.Request{Ask: v1.Line{Speaker: "Tester", Text: "Can you answer the older question?"}}, models: &questionModels{plan: modelpolicy.Plan{RecipientUnresolved: true}}}
	q.recalled = []v1.Line{{MessageID: "old", Speaker: "Julia", Person: s.g.DB.MemoryPerson("#room", "julia!j@irc"), Text: "How does it work?"}}
	if r := s.addressReply(q, "unobserved"); r.Status == "ok" {
		t.Fatal(r)
	}
	if r := s.addressReply(q, "old"); r.Status != "ok" || q.request.ReplyNick() != "Julia" || q.mask != "tester!u@irc" {
		t.Fatal(r)
	}
}
