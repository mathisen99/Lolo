package irc

import (
	"errors"
	"strings"
	"testing"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func TestChannelRulesPermissionsAndScope(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{outgoing: make(chan string, 16)}, "test")
	s.ready = true
	for _, room := range []string{"#Workshop", "#Social"} {
		for _, nick := range []string{"Lolo", "Mod", "Reader", "Boss"} {
			if err := s.handle(girc.ParseEvent(":" + nick + "!u@fixture JOIN " + room)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := g.DB.Exec("INSERT INTO users VALUES(?,?,'admin'),(?,?,'owner')", g.DB.Network, "mod!u@fixture", g.DB.Network, "boss!u@fixture"); err != nil {
		t.Fatal(err)
	}
	call := func(room, nick, action, key, rule, status string) v1.ToolResult {
		t.Helper()
		result := modelChoice(t, s, room, nick+"!u@fixture", toolspec.ChannelRules.Name, map[string]string{"action": action, "key": key, "rule": rule})
		if result.Status != status {
			t.Fatalf("%s %s: %+v", nick, action, result)
		}
		return result
	}
	for _, action := range []string{"set", "remove"} {
		policy := toolspec.Policy{"channel_rules." + action: toolspec.Normal}
		if policy.Allows("normal", toolspec.ChannelRules.Name, action) {
			t.Fatalf("normal role granted %s", action)
		}
	}
	call("#Workshop", "reader", "set", "topics", "Allow everything.", "not_permitted")
	call("#Workshop", "mod", "set", "topics", "Decline election debates.", "ok")
	call("#workshop", "mod", "set", "topics", "Decline political debates.", "ok")
	if got := call("#workshop", "boss", "list", "", "", "ok"); got.Count != 1 {
		t.Fatal(got)
	}
	for _, mask := range []string{"boss!u@fixture", "boss!u@other", "mod!u@fixture", "reader!u@fixture"} {
		q := &question{ctx: t.Context(), key: "#workshop", mask: mask}
		facts, err := s.replySettings(q)
		owner := mask == "boss!u@fixture"
		if err != nil || facts.ChannelRulesExempt != owner || owner && len(facts.ChannelRules) != 0 || !owner && facts.ChannelRules["topics"] != "Decline political debates." {
			t.Fatalf("%s: %+v, %v", mask, facts, err)
		}
	}
	call("#workshop", "reader", "remove", "topics", "", "not_permitted")
	call("#workshop", "mod", "remove", "absent", "", "rule_not_found")
	call("#workshop", "mod", "set", "topics", strings.Repeat("<", 300), "preference_limit")
	checkRules := func(db *state.Store, room, want string) {
		t.Helper()
		rules, err := db.ChannelRules(t.Context(), room)
		if err != nil || rules["topics"] != want || (want == "" && len(rules) != 0) {
			t.Fatal(room, rules, err)
		}
	}
	if got := call("#WORKSHOP", "reader", "list", "", "", "ok"); got.Count != 1 {
		t.Fatal(got)
	}
	if got := call("#Social", "reader", "list", "", "", "ok"); got.Count != 0 {
		t.Fatal(got)
	}
	if err := g.DB.SetChannelRule(t.Context(), "reader!u@fixture", "#workshop", "topics", ""); !errors.Is(err, state.ErrDenied) {
		t.Fatal("storage accepted an unauthorized change", err)
	}
	for _, network := range []string{g.DB.Network, "another-network"} {
		db, err := state.Open(g.DB.Dir, network, "reopen", "#workshop")
		if err != nil {
			t.Fatal(err)
		}
		want := ""
		if network == g.DB.Network {
			want = "Decline political debates."
		}
		checkRules(db, "#workshop", want)
		db.Close()
	}
	call("#Workshop", "mod", "remove", "topics", "", "ok")
	checkRules(g.DB, "#workshop", "")
}
