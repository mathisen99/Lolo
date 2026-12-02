package irc

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func TestFeedbackToolPermissionsAndPersistence(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{outgoing: make(chan string, 32)}, "test")
	s.ready = true
	for _, nick := range []string{"Lolo", "Ann", "Bea", "Mod", "Boss"} {
		if err := s.handle(girc.ParseEvent(":" + nick + "!u@host JOIN #room")); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := g.DB.Exec("INSERT INTO users VALUES(?,?,'admin'),(?,?,'owner')", g.DB.Network, "mod!u@host", g.DB.Network, "boss!u@host"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	report := func(actor, action, kind, body, status, id string) v1.ToolResult {
		return modelChoice(t, s, "#room", actor+"!u@host", toolspec.Reports.Name, map[string]string{"action": action, "kind": kind, "description": body, "status": status, "id": id})
	}
	pref := func(actor, target, action, key, rule string) v1.ToolResult {
		return modelChoice(t, s, "#room", actor+"!u@host", toolspec.Preferences.Name, map[string]string{"action": action, "nick": target, "key": key, "rule": rule})
	}
	require := func(r v1.ToolResult, status string) {
		t.Helper()
		if r.Status != status {
			t.Fatalf("wanted %s, got %+v", status, r)
		}
	}
	bug := report("ann", "submit", "bug", "Replies are clipped.", "", "")
	require(bug, "ok")
	id := fmt.Sprint(bug.Data.(map[string]any)["id"])
	duplicate := report("ann", "submit", "bug", "Replies are clipped.", "", "")
	if duplicate.Data.(map[string]any)["id"] != bug.Data.(map[string]any)["id"] {
		t.Fatal("duplicate submission")
	}
	require(report("bea", "submit", "feature", "Please support italics.", "", ""), "ok")
	require(report("ann", "list", "", "", "", ""), "not_permitted")
	require(report("ann", "close", "", "", "", id), "not_permitted")
	require(report("mod", "close", "", "", "", id), "ok")
	require(report("boss", "close", "", "", "", id), "ok")
	require(report("boss", "close", "", "", "", "99999"), "report_not_found")
	for _, tc := range []struct {
		kind, status string
		count        int
	}{{"bug", "closed", 1}, {"bug", "open", 0}, {"feature", "open", 1}, {"", "all", 2}} {
		r := report("mod", "list", tc.kind, "", tc.status, "")
		require(r, "ok")
		if r.Count != tc.count {
			t.Fatal(r)
		}
	}
	// A fresh bug makes it possible to verify rollback and retry alongside the
	// report already closed by Mod. Feature reports in the same network stay open.
	extra := report("ann", "submit", "bug", "My attachment cannot be read.", "", "")
	require(extra, "ok")
	second := extra.Data.(map[string]any)["id"].(int64)
	pair := fmt.Sprintf("%d,%s", second, id)
	require(report("ann", "close", "", "", "", pair), "not_permitted")
	require(report("boss", "list", "", "", "", pair), "invalid_arguments")
	for _, invalid := range []string{"", "0", "1,,2", "1,", "1,-2", "all", "1-3"} {
		require(report("mod", "close", "", "", "", invalid), "invalid_arguments")
	}
	missing := report("mod", "close", "", "", "", fmt.Sprintf("%d,99999", second))
	require(missing, "report_not_found")
	if missing.Data.(map[string]any)["missing_id"] != int64(99999) {
		t.Fatal(missing)
	}
	requireOpen := report("mod", "list", "bug", "", "open", "")
	if requireOpen.Status != "ok" || requireOpen.Count != 1 {
		t.Fatal(requireOpen)
	}

	receipt := func() (string, int64) {
		t.Helper()
		var actor string
		var at int64
		if err := g.DB.QueryRow("SELECT closed_by,closed_at FROM reports WHERE id=?", id).Scan(&actor, &at); err != nil {
			t.Fatal(err)
		}
		return actor, at
	}
	actor, at := receipt()
	closed := report("boss", "close", "", "", "", pair+", "+id)
	require(closed, "ok")
	if closed.Count != 2 || !slices.Equal(closed.Data.(map[string]any)["ids"].([]int64), []int64{second, bug.Data.(map[string]any)["id"].(int64)}) {
		t.Fatal(closed)
	}
	if who, when := receipt(); who != actor || when != at {
		t.Fatal("a repeat close changed its audit fields")
	}
	require(pref("ann", "", "set", "language", "Use English."), "ok")
	require(pref("ann", "Bea", "set", "language", "Use French."), "not_permitted")
	require(pref("ann", "Bea", "list", "", ""), "not_permitted")
	require(pref("mod", "Bea", "set", "language", "Use Swedish."), "ok")
	require(pref("boss", "Bea", "set", "detail", "Keep it brief."), "ok")
	require(pref("mod", "Missing", "set", "detail", "Be brief."), "identity_unavailable")
	require(pref("bea", "", "set", "language", "Use Finnish."), "ok")
	require(pref("ann", "Bea", "remove", "detail", ""), "not_permitted")
	require(pref("bea", "", "remove", "detail", ""), "ok")
	if r := pref("bea", "", "list", "", ""); r.Count != 1 {
		t.Fatal(r)
	}
	for _, k := range []string{"reply_preferences.others", "manage_reports.close", "manage_reports.list"} {
		if err := g.DB.SetToolRule(state.Actor{Mask: "boss!u@host"}, k, "normal"); !errors.Is(err, state.ErrInvalidRule) {
			t.Fatal(k, err)
		}
	}
	if err := g.DB.SetPreference(ctx, "ann!u@host", "bea!u@host", "language", "English"); !errors.Is(err, state.ErrDenied) {
		t.Fatal(err)
	}
	// A new gateway instance reads the saved records by full network identity.
	reopened, err := state.Open(g.DB.Dir, g.DB.Network, "later", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	for mask, want := range map[string]string{"bea!u@host": "Use Finnish.", "ann!u@host": "Use English.", "bea!u@other": ""} {
		r, err := reopened.ReplyPreferences(ctx, mask)
		if err != nil || r["language"] != want {
			t.Fatal(mask, r, err)
		}
	}
	rows, _, err := reopened.ListReports(ctx, "bug", "closed", 0)
	if err != nil || len(rows) != 2 || rows[0].Reporter != "ann" {
		t.Fatal(rows, err)
	}
	other, err := state.Open(g.DB.Dir, "another-network", "separate", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	r, err := other.ReplyPreferences(ctx, "bea!u@host")
	if err != nil || len(r) != 0 {
		t.Fatal(r, err)
	}
	rows, _, err = other.ListReports(ctx, "", "all", 0)
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}
