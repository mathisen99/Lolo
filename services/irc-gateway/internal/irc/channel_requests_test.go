package irc

import (
	"errors"
	"testing"

	"github.com/lrstanley/girc"
)

func TestPartDuringStartupJoin(t *testing.T) {
	g := fixture(t)
	w := &wire{outgoing: make(chan string, 10)}
	s := newSession(g, w, "c")
	if err := s.handle(girc.ParseEvent(":net 001 Lolo :welcome")); err != nil {
		t.Fatal(err)
	}
	if got := <-w.outgoing; got != "JOIN #test-room" {
		t.Fatal(got)
	}
	if err := g.DB.SetChannel("#test-room", "#test-room", false); err != nil {
		t.Fatal(err)
	}
	s.requestChannel("#test-room", false)
	if len(w.outgoing) != 0 {
		t.Fatal("sent PART before JOIN confirmation")
	}
	if err := s.handle(girc.ParseEvent(":Lolo!l@bot JOIN #test-room")); err != nil {
		t.Fatal(err)
	}
	if got := <-w.outgoing; got != "PART #test-room" {
		t.Fatal(got)
	}
	if err := s.handle(girc.ParseEvent(":Lolo!l@bot PART #test-room")); err != nil {
		t.Fatal(err)
	}

	if _, ok := s.members["#test-room"]; ok || len(s.pending) != 0 {
		t.Fatal("stale membership after PART")
	}
}

func TestAuthErrorBeforeEOF(t *testing.T) {
	g := fixture(t)
	l := connect(t, g)
	l.send(t, "ERROR :SASL authentication required")
	l.peer.Close()
	if err := l.end(t); !errors.Is(err, errAuth) {
		t.Fatal(err)
	}
}
