package irc

import (
	"context"
	"strings"
	"testing"
	"time"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func TestScrimshawPublicationForNormalIRCUser(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{}, "test")
	s.ai = newAI(context.Background())
	room := &channelInfo{}
	q := &question{
		mask: "reader!id@host", key: "#music", nick: "Reader", ctx: context.Background(), room: room, started: time.Now(),
		request: v1.Request{ID: "music", Channel: "#music", Tools: true},
	}
	s.members[q.key] = map[string]string{"reader": q.mask}
	s.info[q.key], s.ai.active[q.request.ID] = room, q
	s.advertiseTools(q)
	if !q.request.ToolAccess.Has(toolspec.Scrimshaw.Name, "") || q.request.ToolAccess.Has(toolspec.PublishPage.Name, "") {
		t.Fatal(q.request.ToolAccess)
	}
	const link = "https://botbin.net/site/aB0012cD3456"
	call := v1.ToolCall{RequestID: q.request.ID, Name: toolspec.Scrimshaw.Name, Round: 1}
	try := func(id, phase, status, detail, want string) {
		t.Helper()
		call.CallID, call.Phase, call.Status, call.Detail = id, phase, status, detail
		if result := s.externalCall(q, call); result.Status != want {
			t.Fatalf("%s %s: got %+v, want %s", id, phase, result, want)
		}
	}
	try("missing", "authorize", "", "", "ok")
	try("missing", "finish", "scrimshaw_source_unavailable", "", "ok")
	try("draft", "authorize", "", "", "ok")
	try("parallel", "authorize", "", "", "already_attempted")
	try("draft", "finish", "invalid_scrimshaw_score", "", "ok")
	try("repair", "authorize", "", "", "ok")
	try("repair", "finish", "ok", link, "ok")
	try("another", "authorize", "", "", "already_attempted")
	s.completeAI(completion{id: q.request.ID, reply: v1.Reply{ID: q.request.ID, Answer: "The music is ready."}})
	if delivered := strings.Join(q.lines, " "); !strings.Contains(delivered, link) {
		t.Fatal(delivered)
	}
	var count int
	err := g.DB.QueryRow("SELECT count(*) FROM artifact_receipts WHERE build=? AND kind=? AND url=?", q.request.ID, call.Name, link).Scan(&count)
	if err != nil || count != 1 {
		t.Fatal(count, err)
	}

	q = &question{mask: q.mask, key: q.key, request: q.request}
	try("lost", "authorize", "", "", "ok")
	try("lost", "finish", "scrimshaw_delivery_unconfirmed", "", "ok")
	try("retry", "authorize", "", "", "already_attempted")
	boss := state.Actor{Mask: "boss!id@host"}
	if _, err := g.DB.Exec("INSERT INTO users VALUES(?,?,'owner')", g.DB.Network, boss.Mask); err != nil {
		t.Fatal(err)
	}
	if err := g.DB.SetToolRule(boss, toolspec.Scrimshaw.Name, "off"); err != nil {
		t.Fatal(err)
	}
	try("disabled", "authorize", "", "", "not_permitted")
}
