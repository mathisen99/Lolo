package irc

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/lrstanley/girc"
)

func TestWaitingCapacityOnlyCountsRequestsThatCannotStart(t *testing.T) {
	g := fixture(t)
	g.Worker = &testWorker{calls: make(chan modelCall, 4)}
	g.toolRequests = make(chan lookup)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := newSession(g, &wire{outgoing: make(chan string, 50), aiOut: make(chan aiPacket, 4)}, "test")
	s.ai = newAI(ctx)
	s.ready = true
	feed := func(line string) {
		t.Helper()
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	feed(":Lolo!b@local JOIN #one")
	feed(":Lolo!b@local JOIN #two")
	for i := 0; i < 13; i++ {
		feed(fmt.Sprintf(":reader%d!u@host PRIVMSG #one :Lolo hello", i))
	}
	feed(":another!u@host PRIVMSG #two :Lolo hello")
	if len(s.ai.active) != 2 || s.ai.active["#two"] == nil || len(s.ai.queue) != 12 {
		t.Fatalf("active=%d waiting=%d", len(s.ai.active), len(s.ai.queue))
	}
	for i, q := range s.ai.queue {
		if q.nick != fmt.Sprintf("reader%d", i+1) {
			t.Fatalf("queue changed order at %d", i)
		}
	}
	feed("@msgid=full :late!u@host PRIVMSG #one :Lolo still there?")
	if err := g.Journal.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		room, scope, mask string
		count             int
	}{{"#one", "channel", "observer", 1}, {"#one", "self", "late!u@host", 1}, {"#one", "self", "observer", 0}, {"#two", "channel", "observer", 0}} {
		tasks, err := g.DB.FindTasks(ctx, tc.room, tc.room, tc.mask, "", tc.scope, "full", "", time.Now(), 10, 0)
		if err != nil || len(tasks) != tc.count {
			t.Fatalf("%+v: %v %v", tc, tasks, err)
		}
		if len(tasks) > 0 {
			log, err := g.DB.TaskLog(ctx, tasks[0], tc.room, 0, time.Now())
			if err != nil || len(log.Events) != 2 || log.Events[1].Kind != "busy" || log.ProviderCalls != 0 {
				t.Fatal(log, err)
			}
			var n int
			if err := g.DB.QueryRow("SELECT count(*) FROM billing_requests WHERE id=?", tasks[0].ID).Scan(&n); err != nil || n != 0 {
				t.Fatal(n, err)
			}
		}
	}
}
