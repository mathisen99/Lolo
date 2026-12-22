package irc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

type modelCall struct {
	q      v1.Request
	answer chan v1.Reply
}
type testWorker struct {
	calls  chan modelCall
	pastes chan v1.Paste
}

func (w *testWorker) Progress(ctx context.Context, q v1.ProgressRequest) (v1.ProgressReply, error) {
	return v1.ProgressReply{ID: q.ID}, nil
}
func (w *testWorker) Generate(ctx context.Context, q v1.Request) (v1.Reply, error) {
	call := modelCall{q, make(chan v1.Reply, 1)}
	select {
	case w.calls <- call:
	case <-ctx.Done():
		return v1.Reply{}, ctx.Err()
	}
	select {
	case r := <-call.answer:
		r.ID = q.ID
		return r, nil
	case <-ctx.Done():
		return v1.Reply{}, ctx.Err()
	}
}
func (w *testWorker) Paste(ctx context.Context, q v1.Paste) (v1.Link, error) {
	select {
	case w.pastes <- q:
	case <-ctx.Done():
	}
	return v1.Link{}, errors.New("fixture paste offline")
}
func (w *testWorker) nextCall(t *testing.T) modelCall {
	t.Helper()
	select {
	case c := <-w.calls:
		return c
	case <-time.After(time.Second):
		t.Fatal("missing call")
	}
	return modelCall{}
}

func TestChannelRelay(t *testing.T) {
	g := fixture(t)
	w := &testWorker{make(chan modelCall, 4), make(chan v1.Paste, 1)}
	g.Worker = w
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := newSession(g, &wire{outgoing: make(chan string, 20), aiOut: make(chan aiPacket, 4)}, "test")
	s.ai = newAI(ctx)
	s.ready = true
	feed := func(raw string) {
		t.Helper()
		if err := s.handle(girc.ParseEvent(raw)); err != nil {
			t.Fatal(err)
		}
	}
	complete := func(id string) {
		t.Helper()
		deadline := time.After(time.Second)
		for {
			select {
			case e := <-s.ai.events:
				s.completeAI(e)
				if e.id == id {
					return
				}
			case <-deadline:
				t.Fatal("missing result for " + id)
			}
		}
	}
	deliver := func() string {
		t.Helper()
		s.tickAI(time.Now())
		select {
		case p := <-s.w.aiOut:
			s.writtenAI(p.id)
			return p.line
		default:
			t.Fatal("missing IRC line")
		}
		return ""
	}
	feed(":Lolo!b@local JOIN #test-room")
	feed(":Lolo!b@local JOIN #else")
	feed(":Mira!i@h PRIVMSG #else :other room secret")
	feed(":Mira!i@h PRIVMSG #test-room :the reference is blue")
	// A direct mention in a PM must not enqueue a question or emit any IRC response.
	pendingWire := len(s.w.outgoing)
	feed(":Mira!i@h PRIVMSG Lolo :Lolo private text")
	feed(":Mira!i@h PRIVMSG LOLO :Lolo, are you there?")
	feed(":Mira!i@h NOTICE Lolo :Lolo, check the time")
	if len(s.ai.active) != 0 || len(s.ai.queue) != 0 || len(s.w.aiOut) != 0 || len(s.w.outgoing) != pendingWire || len(w.calls) != 0 {
		t.Fatal("direct message started work or produced an IRC reply")
	}
	feed(":Mira!i@h PRIVMSG #test-room :bbt_secretABCDEFG1234 Lolo")
	feed(":Mira!i@h PRIVMSG #test-room :https://server/Lolo")
	feed("@batch=old :Mira!i@h PRIVMSG #test-room :Lolo archived")
	feed(":Lolo!b@local PRIVMSG #test-room :Lolo echo")
	feed(":Mira!i@h PRIVMSG #test-room :Lolo what color?")
	first := w.nextCall(t)
	data, _ := json.Marshal(first.q)
	for _, s := range []string{"other room secret", "private text", "archived", "!i@", "bbt_", "Lolo echo"} {
		if strings.Contains(string(data), s) {
			t.Fatal("context leak")
		}
	}
	if !strings.Contains(string(data), "reference is blue") {
		t.Fatal("missed recent context")
	}
	feed(":Rui!i@h PRIVMSG #test-room :Lolo show code")
	second := w.nextCall(t)
	if len(s.ai.active) != 2 || len(s.ai.queue) != 0 {
		t.Fatal("second same-channel question did not start alongside the first")
	}
	const source = "```python\nif True:\n\tprint('[red] https://botbin.net/example-in-source')\n```"
	second.answer <- v1.Reply{Answer: source, Summary: "Prints one.\nCode example."}
	complete(second.q.ID)
	if got := deliver(); !strings.Contains(got, "Rui: Prints one.") {
		t.Fatal(got)
	}
	first.answer <- v1.Reply{Answer: "Blue."}
	complete(first.q.ID)
	if got := deliver(); got != "PRIVMSG #test-room :Code example." || len(s.w.aiOut) != 0 {
		t.Fatalf("interleaved IRC answers: %q, %d more packets", got, len(s.w.aiOut))
	}
	if got := deliver(); got != "PRIVMSG #test-room :Mira: Blue." {
		t.Fatal(got)
	}
	if len(w.pastes) != 0 {
		t.Fatal("gateway chose a publication tool")
	}
	feed(":Mira!i@h PRIVMSG #test-room :Lolo pending")
	stale := w.nextCall(t)
	feed(":Mira!i@h PART #test-room")
	feed(":Mira!other@x JOIN #test-room")
	s.completeAI(completion{id: stale.q.ID, reply: v1.Reply{ID: stale.q.ID, Answer: "stale"}})
	s.tickAI(time.Now())
	if len(s.w.aiOut) != 0 {
		t.Fatal("stale result delivered")
	}
	// Ignored mentions cannot start a turn.
	pass, err := os.ReadFile(g.DB.ClaimFile())
	if err != nil {
		t.Fatal(err)
	}
	owner := state.Actor{Mask: "o!i@host", Connection: "test"}
	if err = g.DB.Claim(owner, strings.TrimSpace(string(pass))); err != nil {
		t.Fatal(err)
	}
	if err = g.DB.SetRole(owner, "mira!other@x", "ignored"); err != nil {
		t.Fatal(err)
	}
	feed(":Mira!other@x PRIVMSG #test-room :Lolo ignored")
	if len(s.ai.active) != 0 || len(s.ai.queue) != 0 {
		t.Fatal("ignored identity accepted")
	}

	// Reply tags supply context. Only a nick mention activates the bot.
	s.enabled["echo-message"] = true
	feed(":Rui!i@h PRIVMSG #test-room :Lolo one more?")
	exchange := w.nextCall(t)
	exchange.answer <- v1.Reply{Answer: "Try cobalt."}
	complete(exchange.q.ID)
	sent := deliver()
	feed("@msgid=blue-reply :Lolo!b@local " + sent)
	feed("@+reply=blue-reply;msgid=r2 :Rui!i@h PRIVMSG #test-room :Why that color?")
	if len(s.ai.active) != 0 || len(s.ai.queue) != 0 {
		t.Fatal("bare reply triggered Lolo")
	}
	feed("@+reply=blue-reply;msgid=r3 :Rui!i@h PRIVMSG #test-room :Lolo, why that color?")
	follow := w.nextCall(t)
	if follow.q.Ask.ReplyTo == "" || follow.q.Ask.AddressedTo != "Lolo" {
		t.Fatal("reply link missing")
	}
	foundParent := false
	for _, line := range follow.q.History {
		if line.MessageID == follow.q.Ask.ReplyTo && line.Text == "Try cobalt." {
			foundParent = true
		}
	}
	if !foundParent {
		t.Fatal("native reply parent lost")
	}
	follow.answer <- v1.Reply{Answer: "It suits the deck."}
	complete(follow.q.ID)
	deliver()
	feed("@+reply=blue-reply :Rui!i@h PRIVMSG #else :Unrelated question?")
	feed(":Rui!i@h PRIVMSG #test-room :Ordinary channel chatter.")
	if len(s.ai.active) != 0 || len(s.ai.queue) != 0 {
		t.Fatal("unaddressed chat triggered Lolo")
	}
	// A single speaker can ask seven successive questions within a minute.
	// Each answer gets its own three IRC lines, including queued follow-ups.
	expected := map[string]bool{}
	ask := func(i int) {
		expected[fmt.Sprintf("Lolo question %d", i)] = true
		feed(fmt.Sprintf(":Rui!i@h PRIVMSG #test-room :Lolo question %d", i))
	}
	// Keep at most four requests outstanding on the same host.
	for i := 1; i <= 4; i++ {
		ask(i)
	}
	for i := 1; i <= 7; i++ {
		if i >= 2 && i <= 4 {
			ask(i + 3)
		}
		s.tickAI(time.Now())
		call := w.nextCall(t)
		if !expected[call.q.Ask.Text] {
			t.Fatalf("duplicate or unexpected question %q", call.q.Ask.Text)
		}
		delete(expected, call.q.Ask.Text)
		call.answer <- v1.Reply{Answer: "first\nsecond\nthird"}
		complete(call.q.ID)
		for _, line := range []string{"Rui: first", "second", "third"} {
			if got := deliver(); got != "PRIVMSG #test-room :"+line {
				t.Fatal(got)
			}
		}
	}
	// Wait for the asynchronous SQLite writer and verify the public activity trail.
	deadline := time.Now().Add(3 * time.Second)
	for {
		var n int
		if err := g.DB.QueryRow("SELECT count(*) FROM events WHERE name='ai.reply'").Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n >= 23 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("missing delivery logs")
		}
		time.Sleep(5 * time.Millisecond)
	}
	for _, want := range []struct{ id, name, actor, body string }{
		{first.q.ID, "ai.question", "Mira", "Lolo what color?"}, {first.q.ID, "ai.generating", "Mira", ""}, {first.q.ID, "ai.reply", "Mira", "Mira: Blue."},
		{second.q.ID, "ai.generating", "Rui", ""},
		{stale.q.ID, "ai.cancelled", "Mira", ""},
	} {
		var actor, body, ch string
		err := g.DB.QueryRow("SELECT actor,coalesce(body,''),channel FROM events WHERE request_id=? AND name=?", want.id, want.name).Scan(&actor, &body, &ch)
		if err != nil || actor != want.actor || body != want.body || ch != "#test-room" {
			t.Fatalf("activity %s %s %q %q %s %v", want.id, want.name, actor, body, ch, err)
		}
	}
	var leaks int
	if err := g.DB.QueryRow("SELECT count(*) FROM events WHERE body LIKE '%private text%' OR body LIKE '%bbt_%' OR body LIKE '%Lolo ignored%'").Scan(&leaks); err != nil || leaks != 0 {
		t.Fatal("private activity text was retained", err)
	}

}
