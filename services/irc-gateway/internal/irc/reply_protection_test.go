package irc

import (
	"context"
	"fmt"
	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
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
	for i := range 10 {
		feed(fmt.Sprintf("@msgid=skipped%d :Relay!u@host PRIVMSG #fixture :Lolo, continue", i))
		s.tickAI(time.Now().Add(progressDelay))
	}
	feed("@msgid=skipped9 :Relay!u@host PRIVMSG #fixture :Lolo, continue")
	if len(worker.calls) != 0 || len(s.ai.active) != 0 || len(s.ai.queue) != 0 || len(s.w.aiOut) != 0 || len(s.w.outgoing) != 0 {
		t.Fatal("silenced relay received feedback or started work")
	}
	feed(":Reader!u@host JOIN #fixture")
	activity := func(room, view, ref, query string) v1.ToolResult {
		return modelChoice(t, s, room, "reader!u@host", toolspec.TaskActivity.Name,
			map[string]string{"view": view, "scope": "channel", "reference": ref, "query": query, "offset": ""})
	}
	for _, id := range []string{"skipped0", "skipped9"} {
		result := activity("#fixture", "inspect", id, "")
		log, ok := result.Data.(state.TaskActivity)
		if !ok || len(log.Events) != 1 || log.Events[0].Kind != "skipped" || log.Events[0].Status != "rapid_replies" || log.ProviderCalls != 0 {
			t.Fatalf("missing pause in channel activity for %s: %+v", id, result)
		}
		if l, ok := g.DB.Parent("#fixture", id); !ok || l.Text != "Lolo, continue" {
			t.Fatal("skipped public mention missing from archive", id)
		}
	}
	now := time.Now()
	lines := s.info["#fixture"].history.Select(now, now, "", 32000)
	var skipped int
	for _, l := range lines {
		if strings.HasPrefix(l.MessageID, "skipped") {
			skipped++
		}
	}
	if skipped != 10 {
		t.Fatal("skipped mentions in recent context", skipped)
	}
	matches := activity("#fixture", "list", "", "Lolo, continue")
	if matches.Count != 10 {
		t.Fatalf("expected one task per distinct public mention: %+v", matches)
	}
	feed(":Lolo!u@host JOIN #other")
	feed(":Reader!u@host JOIN #other")
	if r := activity("#other", "inspect", "skipped0", ""); r.Status != "task_not_found" {
		t.Fatal("pause exposed in another room", r)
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

func TestMorningFollowupsReachWorker(t *testing.T) {
	g := fixture(t)
	worker := &testWorker{calls: make(chan modelCall, 1)}
	g.Worker = worker
	s := newSession(g, &wire{outgoing: make(chan string, 16), aiOut: make(chan aiPacket, 4)}, "fixture")
	s.ai, s.ready = newAI(t.Context()), true
	feed := func(raw string) {
		t.Helper()
		if err := s.handle(girc.ParseEvent(raw)); err != nil {
			t.Fatal(err)
		}
	}
	feed(":Lolo!u@host JOIN #fixture")
	feed(":Reader!u@host JOIN #fixture")
	// Six completed turns at the intervals preceding the missed question.
	now := time.Now()
	for i, seconds := range [][2]int{{144, 138}, {122, 117}, {105, 98}, {79, 74}, {60, 55}, {24, 18}} {
		id := fmt.Sprint(i)
		if a, err := g.DB.AdmitMention("reader!u@host", "#fixture", id, now.Add(-time.Duration(seconds[0])*time.Second)); err != nil || !a.Allowed {
			t.Fatal(i, a, err)
		}
		if err := g.DB.DeliveredTo("reader!u@host", "#fixture", id, now.Add(-time.Duration(seconds[1])*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	for _, text := range []string{"Lolo: would that story be too sad to be funny?", "Lolo: hello?"} {
		feed(":Reader!u@host PRIVMSG #fixture :" + text)
		select {
		case c := <-worker.calls:
			if c.q.Ask.Text != text {
				t.Fatal(c.q.Ask)
			}
			c.answer <- v1.Reply{Answer: "A reply."}
		case <-time.After(time.Second):
			t.Fatal("follow-up did not reach worker", text)
		}
		s.completeAI(<-s.ai.events)
		s.tickAI(time.Now())
		select {
		case p := <-s.w.aiOut:
			if p.line != "PRIVMSG #fixture :Reader: A reply." {
				t.Fatal(p.line)
			}
			s.writtenAI(p.id)
		default:
			t.Fatal("follow-up received no IRC reply", text)
		}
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
	s.enabled["account-tag"] = true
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
		"@account=Tester :Tester!id@home PRIVMSG #fixture :Lolo, can we continue?",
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
