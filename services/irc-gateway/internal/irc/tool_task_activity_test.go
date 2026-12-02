package irc

import (
	"context"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func TestActiveRequestCanSeeNewQueuedMention(t *testing.T) {
	s := newSession(fixture(t), &wire{outgoing: make(chan string, 10)}, "test")
	s.ai = newAI(t.Context())
	s.ready = true
	for _, line := range []string{":Lolo!b@local JOIN #room", ":Reader!i@host JOIN #room", ":Guest!u@host JOIN #room"} {
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	q := &question{key: "#room", nick: "Reader", mask: "reader!i@host", room: s.info["#room"], ctx: ctx, stop: cancel,
		started: time.Now().Add(-time.Minute), request: v1.Request{ID: "active", Channel: "#room"}}
	s.ai.active[q.key] = q
	defer s.closeAI()
	if err := s.handle(girc.ParseEvent("@msgid=new :Guest!u@host PRIVMSG #room :Lolo can you check this?")); err != nil {
		t.Fatal(err)
	}
	if len(s.ai.queue) != 1 {
		t.Fatal("guest mention did not queue")
	}
	j := toolJob{lookup: lookup{ctx: ctx}, q: q, start: time.Now()}
	result := s.taskActivity(j, map[string]string{"view": "inspect", "scope": "channel", "reference": "new"})
	log, ok := result.Data.(state.TaskActivity)
	if !ok || log.ID != s.ai.queue[0].request.ID || len(log.Events) != 2 || log.Events[1].Kind != "queued" {
		t.Fatalf("queued request missing from live activity: %+v", result)
	}
}
