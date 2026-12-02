package irc

import (
	"testing"
	"time"

	"github.com/lrstanley/girc"
)

func TestNickRecoveryDuringRegisteredSession(t *testing.T) {
	g := fixture(t)
	l := connect(t, g)
	l.send(t, ":net 433 * Lolo :in use")
	if got := l.read(t); got != "NICK Lolo_" {
		t.Fatal(got)
	}
	l.send(t, ":net 001 Lolo_ :welcome")
	if got := l.read(t); got != "JOIN #test-room" {
		t.Fatal(got)
	}
	l.send(t, ":Lolo!someone@host NICK :Other")
	if got := l.read(t); got != "NICK Lolo" {
		t.Fatal(got)
	}
	l.send(t, ":net 433 Lolo_ Lolo :in use")
	l.send(t, ":Lolo!someone@host QUIT :leaving")
	l.send(t, "PING :alive")
	if got := l.read(t); got != "PONG :alive" {
		t.Fatal(got)
	}
	l.send(t, ":Lolo_!bot@host NICK :Lolo")
	l.send(t, ":Lolo!bot@host JOIN #test-room")
	if got := l.read(t); got != "WHO #test-room" {
		t.Fatal(got)
	}
	if got := l.read(t); got != "MODE #test-room" {
		t.Fatal(got)
	}
	l.cancel()
	if got := l.read(t); got != "QUIT :Lolo shutting down" {
		t.Fatal(got)
	}
	if err := l.end(t); err != nil {
		t.Fatal(err)
	}
}

func TestNickRecoveryRetriesUntilServerConfirmation(t *testing.T) {
	g := fixture(t)
	g.Config.Nick = "Custom"
	w := &wire{outgoing: make(chan string, 5)}
	s := newSession(g, w, "test")
	s.ready = true
	handle := func(line string) {
		t.Helper()
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	handle(":Custom!u@h NICK :Guest42")
	if s.nickRetry == nil {
		t.Fatal("forced rename did not schedule recovery")
	}
	now := time.Now()
	s.tryPreferredNick(now)
	handle(":net 437 Guest42 Custom :temporarily unavailable")
	handle(":CUSTOM!another@host NICK :custom")
	if s.nick != "Guest42" || s.nickRetry == nil || len(w.outgoing) != 1 {
		t.Fatal("occupied nick changed session state")
	}
	s.tryPreferredNick(now.Add(nickRetryInterval))
	for range 2 {
		select {
		case got := <-w.outgoing:
			if got != "NICK Custom" {
				t.Fatal(got)
			}
		default:
			t.Fatal("missing preferred nick retry")
		}
	}
	handle(":Guest42!u@h NICK :Custom")
	s.tryPreferredNick(now.Add(2 * nickRetryInterval))
	if s.nick != "Custom" || s.nickRetry != nil || len(w.outgoing) != 0 {
		t.Fatal("recovery did not stop on confirmation")
	}
}
