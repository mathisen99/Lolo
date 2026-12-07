package irc

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func TestChannelAdminIsolationAndRevocation(t *testing.T) {
	s, owner := ownerTargetFixture(t)
	const member = "player!id@fixture"
	for _, nick := range []string{"Lolo", "Owner", "Player"} {
		if err := s.handle(girc.ParseEvent(":" + nick + "!id@fixture JOIN #other")); err != nil {
			t.Fatal(err)
		}
	}
	role := func(scope, assignment, ch string) v1.ToolResult {
		return modelChoice(t, s, "#room", owner.mask, toolspec.RoleChange.Name, map[string]string{"role": assignment, "nick": "Player", "scope": scope, "channel": ch})
	}
	expect := func(r v1.ToolResult, status string) {
		t.Helper()
		if r.Status != status {
			t.Fatalf("expected %s, got %+v", status, r)
		}
	}
	check := func(db *state.Store, room, want string) {
		t.Helper()
		got, err := db.ChannelRole(member, room)
		if got != want || err != nil {
			t.Fatalf("%s: %q, %v", room, got, err)
		}
	}
	expect(role("channel", "admin", ""), "ok")
	expect(modelChoice(t, s, "#room", owner.mask, toolspec.RoleChange.Name, map[string]string{"role": "normal", "nick": "Player"}), "role_scope_required")
	check(s.g.DB, "#room", toolspec.ChannelAdmin)
	check(s.g.DB, "#other", "normal")
	reopened, err := state.Open(s.g.DB.Dir, s.g.DB.Network, "reopen", owner.key)
	if err != nil {
		t.Fatal(err)
	}
	check(reopened, "#room", toolspec.ChannelAdmin)
	reopened.Close()
	if actual, err := s.g.DB.Role(member); err != nil || actual != "normal" {
		t.Fatal(actual, err)
	}
	set := map[string]string{"action": "set", "key": "tone", "rule": "Keep it civil."}
	expect(modelChoice(t, s, "#room", member, toolspec.ChannelRules.Name, set), "ok")
	expect(modelChoice(t, s, "#other", member, toolspec.ChannelRules.Name, set), "not_permitted")
	s.members["#room"]["player"] = "player!else@fixture"
	expect(modelChoice(t, s, "#room", "player!else@fixture", toolspec.ChannelRules.Name, set), "not_permitted")
	s.members["#room"]["player"] = member
	for _, tool := range []toolspec.Definition{toolspec.RoleChange, toolspec.ChannelChange, toolspec.IgnoreList, toolspec.PolicyChange} {
		expect(modelChoice(t, s, "#room", member, tool.Name, tradeFields(tool, nil)), "not_permitted")
	}
	expect(modelChoice(t, s, "#room", member, toolspec.FeedWatches.Name, tradeFields(toolspec.FeedWatches, map[string]string{"action": "create", "source": v1.HackerNewsTop, "order": "ranked", "channel": "#other"})), "not_permitted")
	id, err := s.g.DB.ChangeNote(t.Context(), "#room", owner.mask, "channel", "save", "Shared", "original", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.g.DB.ChangeNote(t.Context(), "#room", member, "channel", "update", "Edited", "edit", id, false); err != nil {
		t.Fatal(err)
	}
	q := &question{mask: member, nick: "Player", key: "#room", room: s.info["#room"], ctx: t.Context(), request: v1.Request{Tools: true, ID: "outstanding"}, started: time.Now()}
	s.advertiseTools(q)
	q.uses = []toolUse{{name: toolspec.ChannelRules.Name, op: "set"}}
	if !s.current(q) {
		t.Fatal("valid grant unavailable")
	}
	expect(role("channel", "admin", "#OTHER"), "ok")
	expect(role("channel", "normal", "#ROOM"), "ok")
	if s.current(q) {
		t.Fatal("revoked grant still authorizes outstanding work")
	}
	check(s.g.DB, "#other", toolspec.ChannelAdmin)
	expect(role("network", "admin", ""), "ok")
	check(s.g.DB, "#elsewhere", "admin")
	expect(role("channel", "admin", ""), "network_admin_active")
	expect(role("only_channel", "admin", ""), "ok")
	check(s.g.DB, "#room", toolspec.ChannelAdmin)
	check(s.g.DB, "#other", "normal")
	check(s.g.DB, "#elsewhere", "normal")
	if err = s.g.DB.SetRole(state.Actor{Mask: "mod!id@fixture"}, member, "ignored"); !errors.Is(err, state.ErrDenied) {
		t.Fatal(err)
	}
	if err = s.g.DB.SetChannelAdmin(state.Actor{Mask: "mod!id@fixture"}, member, "#other", "admin", "channel"); !errors.Is(err, state.ErrDenied) {
		t.Fatal(err)
	}
	if err = s.g.DB.SetChannelAdmin(state.Actor{Mask: owner.mask}, owner.mask, "#room", "admin", "only_channel"); !errors.Is(err, state.ErrDenied) {
		t.Fatal(err)
	}
	expect(role("network", "ignored", ""), "ok")
	check(s.g.DB, "#room", "ignored")
	expect(role("network", "normal", ""), "ok")
	check(s.g.DB, "#room", "normal")
	expect(modelChoice(t, s, "#room", owner.mask, toolspec.RoleChange.Name, map[string]string{"role": "admin", "nick": "Player"}), "ok")
	check(s.g.DB, "#room", toolspec.ChannelAdmin)
	check(s.g.DB, "#other", "normal")
}

func TestChannelAdminFeedBoundaries(t *testing.T) {
	s, q := ownerTargetFixture(t)
	const member = "player!id@fixture"
	if err := s.g.DB.SetChannelAdmin(state.Actor{Mask: q.mask}, member, q.key, "admin", "channel"); err != nil {
		t.Fatal(err)
	}
	var otherID string
	for _, room := range []string{"#other", q.key} {
		w := state.FeedWatch{Room: room, Owner: q.mask, Source: v1.HackerNewsTop, Cutoff: 10, Ranked: true}
		id, err := s.g.DB.SaveFeedWatch(q.ctx, w, v1.FeedSnapshot{}, false, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if room == "#other" {
			otherID = strconv.FormatInt(id, 10)
		}
	}
	run := func(op, id string) v1.ToolResult {
		a := tradeFields(toolspec.FeedWatches, map[string]string{"action": op, "id": id})
		return modelChoice(t, s, q.key, member, toolspec.FeedWatches.Name, a)
	}
	if r := run("list", ""); r.Status != "ok" || r.Count != 1 || r.Data.([]state.FeedWatch)[0].Room != q.key {
		t.Fatal(r)
	}
	for _, op := range []string{"inspect", "pause", "remove", "edit"} {
		if r := run(op, otherID); r.Status != "watch_unavailable" {
			t.Fatal(op, r)
		}
	}
	// A stored watch continues to require its owner's rights in its destination.
	p := toolspec.Policy{}
	for _, room := range []string{q.key, "#other"} {
		r, err := s.g.DB.ChannelRole(member, room)
		if err != nil || p.Allows(r, toolspec.FeedWatches.Name, "create") != (room == q.key) {
			t.Fatal(room, r, err)
		}
	}
}
