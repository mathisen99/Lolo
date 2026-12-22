package irc

import (
	"context"
	"encoding/json"
	v1 "lolo.local/contracts/v1"
	"testing"
	"time"
)

func TestSpendingLookupChecksLiveIdentity(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{}, "test")
	const owner = "boss!id@cloak"
	if _, err := g.DB.Exec("INSERT INTO users VALUES(?,?,'owner')", g.DB.Network, owner); err != nil {
		t.Fatal(err)
	}
	q := &question{mask: "boss!id@other", nick: "Boss", key: "#room", ctx: context.Background(), started: time.Now(), request: v1.Request{ID: "current", Tools: true}}
	s.advertiseTools(q)
	s.members[q.key] = map[string]string{"boss": q.mask, "mira": "mira!u@host"}
	ask := func(subject, op string) string {
		args, _ := json.Marshal(map[string]string{"subject": subject, "from": "start", "through": "today"})
		return s.externalCall(q, v1.ToolCall{Name: "get_usage", Phase: "authorize", Round: 1, Operation: op, Arguments: args, CallID: subject + op}).Status
	}
	if got := ask("everyone", "others"); got != "not_permitted" {
		t.Fatal(got)
	}
	if got := ask("Mira", "self"); got != "invalid_subject" {
		t.Fatal(got)
	}
	if got := ask("self", "self"); got != "ok" {
		t.Fatal(got)
	}
	q.mask = owner
	s.members[q.key]["boss"] = owner
	s.advertiseTools(q)
	if got := ask("Mira", "others"); got != "ok" {
		t.Fatal(got)
	}
	if got := ask("everyone", "others"); got != "ok" {
		t.Fatal(got)
	}
	if got := ask("Gone", "others"); got != "identity_unavailable" {
		t.Fatal(got)
	}
}
