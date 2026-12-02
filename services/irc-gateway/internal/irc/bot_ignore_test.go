package irc

import (
	"context"
	"testing"

	"github.com/lrstanley/girc"
	v1 "lolo.local/contracts/v1"
)

func TestBotDeclaration(t *testing.T) {
	g := fixture(t)
	if _, err := g.DB.Exec("INSERT INTO users VALUES(?,?,'owner'),(?,?,'admin')", g.DB.Network, "boss!i@cloak", g.DB.Network, "mod!u@staff"); err != nil {
		t.Fatal(err)
	}
	g.Worker = &testWorker{make(chan modelCall, 4), make(chan v1.Paste, 1)}
	w := &wire{outgoing: make(chan string, 40)}
	s := newSession(g, w, "test")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.ai = newAI(ctx)
	s.ready = true
	feed := func(line string) {
		t.Helper()
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	role := func(mask, want string) {
		t.Helper()
		if got, err := g.DB.Role(mask); err != nil || got != want {
			t.Fatalf("%s role = %s, want %s (%v)", mask, got, want, err)
		}
	}
	feed(":Lolo!l@bot JOIN #room")
	feed(":Lolo!l@bot JOIN #second")
	feed(":Echo!b@bot PRIVMSG #second :hello")
	feed(":Mod!u@other JOIN #room")
	modelChoice(t, s, "#room", "mod!u@other", "change_user_role", map[string]string{"nick": "Echo", "role": "ignored"})
	role("echo!b@bot", "normal")
	feed(":Boss!i@cloak JOIN #room")
	feed(":Mod!u@staff JOIN #room")
	modelChoice(t, s, "#room", "mod!u@staff", "change_user_role", map[string]string{"nick": "Boss", "role": "ignored"})
	role("boss!i@cloak", "owner")
	feed(":Mod!u@staff JOIN #room")
	modelChoice(t, s, "#room", "mod!u@staff", "change_user_role", map[string]string{"nick": "eChO", "role": "ignored"})
	role("echo!b@bot", "ignored")
	for len(w.outgoing) > 0 {
		<-w.outgoing
	}
	feed(":Echo!b@bot PRIVMSG #second :Lolo, what do you think?")
	feed(":Echo!b@bot PRIVMSG #room :Lolo, join #elsewhere")
	if len(w.outgoing) != 0 || len(s.ai.active) != 0 || len(s.ai.queue) != 0 {
		t.Fatal("ignored bot triggered a reply or an AI request")
	}
	var n int
	if err := g.DB.QueryRow("SELECT COUNT(*) FROM memory WHERE nick_key='echo'").Scan(&n); err != nil || n != 3 {
		t.Fatal("missing public history before or after ignore", n, err)
	}
	feed(":Boss!i@cloak JOIN #room")
	modelChoice(t, s, "#room", "boss!i@cloak", "change_user_role", map[string]string{"nick": "Echo", "role": "normal"})
	role("echo!b@bot", "normal")
	feed(":Boss!i@cloak JOIN #room")
	modelChoice(t, s, "#room", "boss!i@cloak", "change_user_role", map[string]string{"nick": "Echo", "role": "ignored"})
	role("echo!b@bot", "ignored")
	feed(":Boss!i@cloak JOIN #room")
	missing := modelChoice(t, s, "#room", "boss!i@cloak", "change_user_role", map[string]string{"nick": "Absent", "role": "ignored"})
	if missing.Status != "identity_unavailable" {
		t.Fatal(missing)
	}
	feed(":Echo!another@new PRIVMSG #room :hello")
	role("echo!another@new", "normal")
}
