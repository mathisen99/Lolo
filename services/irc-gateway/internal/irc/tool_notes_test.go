package irc

import (
	"fmt"
	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"testing"
)

func TestNotesAndPageRequestsAreScoped(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{outgoing: make(chan string, 30)}, "notes")
	s.ready = true
	for _, n := range []string{"Lolo", "Ann", "Bob"} {
		if e := s.handle(girc.ParseEvent(":" + n + "!u@host JOIN #room")); e != nil {
			t.Fatal(e)
		}
	}
	note := func(n, op, scope, id, body string) v1.ToolResult {
		return modelChoice(t, s, "#room", n+"!u@host", toolspec.Notes.Name, map[string]string{"action": op, "scope": scope, "id": id, "text": body})
	}
	r := note("ann", "save", "personal", "", "read chapter two")
	if r.Status != "ok" {
		t.Fatal(r)
	}
	if note("bob", "list", "personal", "", "").Count != 0 || note("ann", "find", "personal", "", "chapter").Count != 1 {
		t.Fatal("private note scopes")
	}
	r = note("ann", "save", "channel", "", "book club")
	id := fmt.Sprint(r.Data.(map[string]any)["id"])
	if note("bob", "find", "channel", "", "book").Count != 1 || note("bob", "forget", "channel", id, "").Status == "ok" {
		t.Fatal("shared note ownership")
	}
	if r := modelChoice(t, s, "#room", "ann!u@host", toolspec.PageStatus.Name, map[string]string{"action": "own", "id": ""}); r.Status != "ok" {
		t.Fatal(r)
	}
}
