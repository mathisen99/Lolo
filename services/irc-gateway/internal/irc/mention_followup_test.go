package irc

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lrstanley/girc"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func TestMentionFollowupChannelBurst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := fixture(t)
		cfg, err := ConfigFromEnv()
		if err != nil {
			t.Fatal(err)
		}
		g.Config.MentionWait = cfg.MentionWait
		w := &testWorker{calls: make(chan modelCall, 2)}
		g.Worker = w
		l := connect(t, g)
		l.send(t, ":net 001 Lolo :welcome")
		l.read(t) // JOIN
		for _, room := range []string{"#test-room", "#other"} {
			l.send(t, ":Lolo!b@home JOIN "+room)
			l.read(t) // WHO
			l.read(t) // MODE
		}
		want := []string{"Lolo, which GGUF should I use?", "no GGUF files found", "Available files:", "- BF16.gguf", "- Q2.gguf", "actually I need Q2"}
		l.send(t, "@msgid=ask :Reader!i@host PRIVMSG #test-room :"+want[0])
		synctest.Wait()
		time.Sleep(time.Second)
		for _, line := range []string{
			"@msgid=log :reader!i@host PRIVMSG #TEST-ROOM :" + want[1],
			"@msgid=log :Reader!i@host PRIVMSG #test-room :" + want[1],
			":Peer!i@else PRIVMSG #test-room :someone else's comment",
			":Reader!i@host PRIVMSG #other :different channel",
			":Reader!i@host PRIVMSG Lolo :private message",
			":Reader!i@host PRIVMSG #test-room :password=private-fixture",
			":Reader!i@host PRIVMSG #test-room :!command",
			"@batch=old :Reader!i@host PRIVMSG #test-room :replayed",
			":Reader!i@host PRIVMSG #test-room :Peer: a side conversation",
			"@+reply=elsewhere :Reader!i@host PRIVMSG #test-room :a different thread",
			"@+reply=log :Reader!i@host PRIVMSG #test-room :" + want[2],
			":Reader!i@host PRIVMSG #test-room :" + want[3],
			":Reader!i@host PRIVMSG #test-room :" + want[4],
		} {
			l.send(t, line)
		}
		time.Sleep(time.Second)
		l.send(t, ":Reader!i@host PRIVMSG #test-room :"+want[5])
		l.send(t, "PING :still-here")
		if got := l.read(t); got != "PONG :still-here" {
			t.Fatal(got)
		}
		time.Sleep(time.Second)
		l.send(t, ":Peer!i@else PRIVMSG #test-room :still chatting")
		time.Sleep(499 * time.Millisecond)
		synctest.Wait()
		if len(w.calls) != 0 {
			t.Fatal("worker started before the speaker finished")
		}
		start := time.Now()
		call := w.nextCall(t)
		if time.Since(start) > 85*time.Millisecond {
			t.Fatal("mention did not start on the next gateway tick")
		}
		if call.q.Ask.MessageID != "ask" || call.q.Ask.Text != strings.Join(want, "\n") || len(call.q.History) != 0 {
			t.Fatalf("unexpected worker input: %+v, history %+v", call.q.Ask, call.q.History)
		}
		call.answer <- v1.Reply{Answer: "Use Q2.gguf."}
		if got := l.read(t); got != "PRIVMSG #test-room :Reader: Use Q2.gguf." {
			t.Fatal(got)
		}
		l.send(t, ":Reader!i@host PRIVMSG #test-room :late line")
		time.Sleep(2 * time.Second)
		if len(w.calls) != 0 {
			t.Fatal("untagged line started another request")
		}
		l.cancel()
		l.read(t) // QUIT
		l.end(t)
	})
}

func mentionFixture(t *testing.T) (*session, *testWorker, func(string)) {
	t.Helper()
	g := fixture(t)
	g.Config.MentionWait = defaultMentionWait
	w := &testWorker{calls: make(chan modelCall, 8)}
	g.Worker = w
	g.toolRequests = make(chan lookup)
	s := newSession(g, &wire{outgoing: make(chan string, 16), aiOut: make(chan aiPacket, 4)}, "test")
	s.ai, s.ready = newAI(t.Context()), true
	t.Cleanup(s.closeAI)
	feed := func(line string) {
		t.Helper()
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	feed(":Lolo!b@home JOIN #room")
	return s, w, feed
}

func TestMentionFollowupQueueAndActivity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w, feed := mentionFixture(t)
		feed(":Reader!i@host PRIVMSG #room :Lolo first question")
		feed("@msgid=second :Reader!i@host PRIVMSG #room :Lolo second question")
		feed(":Reader!i@host PRIVMSG #room :a correction")
		if got := w.nextCall(t).q.Ask.Text; got != "Lolo first question" {
			t.Fatal(got)
		}
		feed(":Gone!i@host PRIVMSG #room :Lolo listen")
		feed(":Gone!i@host CHGHOST i new-host")
		feed(":Gone!i@new-host PRIVMSG #room :different identity")
		feed(":Peer!u@host PRIVMSG #room :Lolo other question")
		time.Sleep(s.g.Config.MentionWait)
		s.tickAI(time.Now())
		second := w.nextCall(t)
		if second.q.Ask.Text != "Lolo second question\na correction" || len(s.ai.queue) != 1 {
			t.Fatal(second.q.Ask, len(s.ai.queue))
		}
		// Both slots are busy. An expired collection window stays closed.
		feed(":Peer!u@host PRIVMSG #room :too late")
		second.answer <- v1.Reply{Answer: "Understood."}
		s.completeAI(<-s.ai.events)
		s.tickAI(time.Now())
		s.writtenAI((<-s.w.aiOut).id)
		s.tickAI(time.Now())
		if got := w.nextCall(t).q.Ask.Text; got != "Lolo other question" {
			t.Fatal(got)
		}
		log := modelChoice(t, s, "#room", "reader!i@host", "task_activity", map[string]string{"view": "inspect", "scope": "self", "reference": "second", "query": "", "offset": ""})
		activity, ok := log.Data.(state.TaskActivity)
		if !ok || activity.ID != second.q.ID {
			t.Fatal(log)
		}
		var kinds []string
		for _, e := range activity.Events {
			kinds = append(kinds, e.Kind)
		}
		if !slices.Equal(kinds, []string{"question", "generating", "usage", "reply"}) {
			t.Fatal(kinds)
		}
		var count int
		if err := s.g.DB.QueryRow("SELECT count(*) FROM guard_intake WHERE room='#room'").Scan(&count); err != nil || count != 4 {
			t.Fatal(count, err)
		}
	})
}

func TestMentionFollowupHardDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, w, feed := mentionFixture(t)
		feed(":Reader!i@host PRIVMSG #room :Lolo explain")
		for i := 1; i <= 5; i++ {
			time.Sleep(time.Second)
			feed(fmt.Sprintf(":Reader!i@host PRIVMSG #room :line %d", i))
		}
		if got := w.nextCall(t).q.Ask.Text; got != "Lolo explain\nline 1\nline 2\nline 3\nline 4" {
			t.Fatal(got)
		}
	})
}

func TestCollectingMentionsRespectQueueCapacity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _, feed := mentionFixture(t)
		for i := range 15 {
			feed(fmt.Sprintf(":Reader%d!i@host%d PRIVMSG #room :Lolo hello", i, i))
		}
		if len(s.ai.active) != 0 || len(s.ai.queue) != 14 {
			t.Fatalf("collecting %d, active %d", len(s.ai.queue), len(s.ai.active))
		}
		time.Sleep(s.g.Config.MentionWait)
		s.tickAI(time.Now())
		if len(s.ai.active) != 2 || len(s.ai.queue) != 12 || s.ai.queue[0].nick != "Reader2" || s.ai.queue[11].nick != "Reader13" {
			t.Fatal("collection changed queue capacity or order")
		}
	})
}

func TestMentionFollowupPrivacyAndOverflow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w, feed := mentionFixture(t)
		send := func(body string) { feed(":Reader!i@host PRIVMSG #room :" + body) }
		send("Lolo, why did Kai join #garden with a key?")
		send("I saw Guest!one@host there")
		send("and Guest!two@host")
		time.Sleep(s.g.Config.MentionWait)
		s.tickAI(time.Now())
		call := w.nextCall(t)
		want := "Lolo, why did Kai join #garden [parameters withheld]?\nI saw guest there\nand guest"
		if call.q.Ask.Text != want || call.q.ToolAccess.Has("manage_notes", "save") {
			t.Fatal(call.q.Ask, call.q.ToolAccess)
		}
		if mask, seen := s.ai.active[call.q.ID].explicitMasks["guest"]; !seen || mask != "" {
			t.Fatal("conflicting explicit identities incorrectly resolved")
		}
		feed("@msgid=large :Reader!i@host PRIVMSG #room :Lolo review the following")
		for range 20 {
			send(strings.Repeat("x", 450))
		}
		time.Sleep(s.g.Config.MentionWait)
		s.tickAI(time.Now())
		if len(w.calls) != 0 || len(s.ai.queue) != 0 || len(s.ai.active) != 1 {
			t.Fatal("oversized paste sent a partial request")
		}
		log := modelChoice(t, s, "#room", "reader!i@host", "task_activity", map[string]string{"view": "inspect", "scope": "self", "reference": "large", "query": "", "offset": ""})
		activity, ok := log.Data.(state.TaskActivity)
		if !ok || len(activity.Events) != 2 || activity.Events[1].Status != "question_too_long" || activity.ProviderCalls != 0 {
			t.Fatal(log)
		}
	})
}
