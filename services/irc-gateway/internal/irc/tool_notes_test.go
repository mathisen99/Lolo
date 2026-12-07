package irc

import (
	"fmt"
	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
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

func TestPersonalNotePagesAcrossChannels(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{outgoing: make(chan string, 30)}, "notes")
	s.ready = true
	const room, mask = "#room", "ann!u@host"
	for _, line := range []string{":Lolo!u@host JOIN #room", ":Ann!u@host JOIN #room"} {
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 51; i++ {
		ch := "#other"
		if i == 51 {
			ch = room
		}
		if _, err := g.DB.ChangeNote(t.Context(), ch, mask, "personal", "save", fmt.Sprintf("chapter %d", i), "seed", 0, false); err != nil {
			t.Fatal(err)
		}
	}
	_, err := g.DB.Exec(`INSERT INTO notes(network,room,author,scope,body,created,origin) VALUES
		(?, '#other','ann!u@different','personal','chapter for someone else',0,'seed'),
		(?, '#other',?,'channel','chapter for another room',0,'seed'),
		('another-network','#room',?,'personal','chapter for another network',0,'seed')`, g.DB.Network, g.DB.Network, mask, mask)
	if err != nil {
		t.Fatal(err)
	}
	call := func(action, scope, text, channel, id string) v1.ToolResult {
		return modelChoice(t, s, room, mask, toolspec.Notes.Name, map[string]string{
			"action": action, "scope": scope, "text": text, "channel": channel, "id": id,
		})
	}
	first := call("list", "personal", "", "", "")
	page, ok := first.Data.(state.NotePage)
	if !ok || first.Status != "ok" || first.Count != 50 || page.NextBefore != 2 || page.Notes[0].Text != "chapter 51" {
		t.Fatal(first)
	}
	last := call("list", "personal", "", "", fmt.Sprint(page.NextBefore))
	page, ok = last.Data.(state.NotePage)
	if !ok || last.Count != 1 || page.NextBefore != 0 || page.Notes[0].Text != "chapter 1" || page.Notes[0].Channel != "#other" {
		t.Fatal(last)
	}
	for _, tc := range []struct {
		action, scope, text, channel, id, status string
		count                                    int
	}{
		{"find", "personal", "CHAPTER 1", "", "", "ok", 11},
		{"find", "personal", "chapter", "#ROOM", "", "ok", 1},
		{"list", "channel", "", "", "", "ok", 0},
		{"list", "channel", "", "#other", "", "invalid_arguments", 0},
		{"find", "personal", "chapter", "", "-1", "invalid_arguments", 0},
		{"update", "personal", "changed", "#other", "1", "invalid_arguments", 0},
		{"forget", "personal", "", "", "1", "note_unavailable", 0},
	} {
		result := call(tc.action, tc.scope, tc.text, tc.channel, tc.id)
		if result.Status != tc.status || result.Count != tc.count {
			t.Errorf("%+v: %+v", tc, result)
		}
	}
	old := modelChoice(t, s, room, mask, toolspec.Notes.Name, map[string]string{"action": "list", "scope": "personal", "text": "", "id": ""})
	if notes, ok := old.Data.([]state.Note); !ok || old.Count != 1 || notes[0].Channel != room {
		t.Fatalf("old worker room lookup: %+v", old)
	}
}
