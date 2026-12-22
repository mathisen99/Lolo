package irc

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func TestKeylessJoinMention(t *testing.T) {
	g := fixture(t)
	claim, err := os.ReadFile(g.DB.ClaimFile())
	if err != nil {
		t.Fatal(err)
	}
	if err = g.DB.Claim(state.Actor{Mask: "mathisen!ident@cloak"}, strings.TrimSpace(string(claim))); err != nil {
		t.Fatal(err)
	}
	worker := &testWorker{make(chan modelCall, 4), make(chan v1.Paste, 1)}
	g.Worker = worker
	g.toolRequests = make(chan lookup)
	w := &wire{outgoing: make(chan string, 20)}
	s := newSession(g, w, "fixture")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.ai = newAI(ctx)
	s.ready = true
	s.enabled["account-tag"] = true
	feed := func(line string) {
		t.Helper()
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	feed(":Lolo!l@bot JOIN #test-room")
	for len(w.outgoing) > 0 {
		<-w.outgoing
	}
	send := func(body string) { feed("@account=Mathisen :Mathisen!ident@cloak PRIVMSG #test-room :" + body) }
	for _, text := range []string{"Lolo join #private some-key", "Lolo join #example.net channel", "Lolo, verify how this works", "Lolo, who is on the ignore list?", "Lolo, Echo is a bot", "Lolo, is Echo a bot?", "Lolo, what did I tell you last week?", "Lolo, why did Kai join #garden after lunch?", "Lolo, I saw Kai join #garden earlier today."} {
		send(text)
		select {
		case call := <-worker.calls:
			want := text
			if strings.HasPrefix(text, "Lolo join ") {
				want = text[:strings.LastIndexByte(text, ' ')] + " [redacted]"
			}
			discussion := strings.Contains(text, "#garden")
			if discussion {
				want = text[:strings.Index(text, "#garden")+len("#garden")] + " [parameters withheld]" + text[len(text)-1:]
			}
			if call.q.Ask.Text != want || call.q.ToolAccess == nil || call.q.ToolAccess.Has("change_channel", "") == discussion || !call.q.ToolAccess.Has("history_search", "self") {
				t.Fatal(call.q)
			}
			if len(w.outgoing) != 0 {
				t.Fatal("an action ran before the model chose a tool")
			}
			s.finish(s.ai.active[call.q.ID])
		case <-time.After(time.Second):
			t.Fatalf("mention did not reach model: %s", text)
		}
	}
}
