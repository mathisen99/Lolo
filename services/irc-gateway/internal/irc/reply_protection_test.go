package irc

import (
	"context"
	"github.com/lrstanley/girc"
	v1 "lolo.local/contracts/v1"
	"strings"
	"testing"
	"time"
)

func TestUnlistedRelayIsSilencedBeforeBillingOrProgress(t *testing.T) {
	g := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	worker := &testWorker{calls: make(chan modelCall, 12)}
	g.Worker = worker
	s := newSession(g, &wire{outgoing: make(chan string, 16), aiOut: make(chan aiPacket, 16)}, "test")
	s.ai = newAI(ctx)
	s.ready = true
	feed := func(line string) {
		t.Helper()
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	feed(":Lolo!b@host JOIN #fixture")
	feed(":Relay!u@host JOIN #fixture")
	for len(s.w.outgoing) > 0 {
		line := <-s.w.outgoing
		if strings.HasPrefix(line, "PRIVMSG ") {
			t.Fatal(line)
		}
	}
	for i := 0; i < 6; i++ {
		feed(":Relay!u@host PRIVMSG #fixture :Lolo, keep going")
		select {
		case c := <-worker.calls:
			c.answer <- v1.Reply{Answer: "A reply."}
		case <-time.After(time.Second):
			t.Fatal("worker did not receive expected question")
		}
		s.completeAI(<-s.ai.events)
		s.tickAI(time.Now())
		p := <-s.w.aiOut
		s.writtenAI(p.id)
	}
	for range 10 {
		feed(":Relay!u@host PRIVMSG #fixture :Lolo, continue")
		s.tickAI(time.Now().Add(progressDelay))
	}
	if len(worker.calls) != 0 || len(s.ai.active) != 0 || len(s.ai.queue) != 0 || len(s.w.aiOut) != 0 || len(s.w.outgoing) != 0 {
		t.Fatal("silenced relay received feedback or started work")
	}
	var billed, trips int
	if err := g.DB.QueryRow("SELECT count(*) FROM billing_requests").Scan(&billed); err != nil || billed != 6 {
		t.Fatal(billed, err)
	}
	if err := g.DB.QueryRow("SELECT count(*) FROM events WHERE name='ai.skipped' AND summary LIKE 'Automatic reply pause%'").Scan(&trips); err != nil || trips != 1 {
		t.Fatal(trips, err)
	}
	role, err := g.DB.Role("relay!u@host")
	if err != nil || role != "normal" {
		t.Fatal("loop guard changed a permanent role", role, err)
	}
}

func TestPreviouslyPausedOwnerReceivesChannelReply(t *testing.T) {
	g := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	worker := &testWorker{calls: make(chan modelCall, 1)}
	g.Worker = worker
	s := newSession(g, &wire{outgoing: make(chan string, 8), aiOut: make(chan aiPacket, 1)}, "fixture")
	s.ai, s.ready = newAI(ctx), true
	const mask = "tester!id@home"
	const room = "#fixture"
	if _, err := g.DB.Exec("INSERT INTO users VALUES(?,?,'owner')", g.DB.Network, mask); err != nil {
		t.Fatal(err)
	}
	if _, err := g.DB.Exec("INSERT INTO guard_pauses VALUES(?,?,?,'reciprocal_replies',?)", g.DB.Network, "user/"+g.DB.MemoryPerson("reply-protection", mask), "tester", time.Now().Add(30*time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		":Lolo!u@host JOIN #fixture",
		":Tester!id@home JOIN #fixture",
		":Tester!id@home PRIVMSG Lolo :Lolo, private question",
		":Tester!id@home PRIVMSG #fixture :Lolo, can we continue?",
	} {
		if err := s.handle(girc.ParseEvent(raw)); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case c := <-worker.calls:
		if c.q.Channel != room || c.q.Ask.Text != "Lolo, can we continue?" {
			t.Fatal(c.q.Channel, c.q.Ask.Text)
		}
		c.answer <- v1.Reply{Answer: "Yes."}
	case <-time.After(time.Second):
		t.Fatal("owner channel mention did not reach the worker")
	}
	s.completeAI(<-s.ai.events)
	s.tickAI(time.Now())
	select {
	case p := <-s.w.aiOut:
		if p.line != "PRIVMSG #fixture :Tester: Yes." {
			t.Fatal(p.line)
		}
		s.writtenAI(p.id)
	default:
		t.Fatal("owner did not receive channel reply")
	}
}
