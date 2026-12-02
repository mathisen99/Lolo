package state

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	v1 "lolo.local/contracts/v1"
)

func TestTaskActivityIsScopedAndNeverReturnsRawLogs(t *testing.T) {
	s, err := Open(t.TempDir(), "one", "run", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	before := now.Add(-time.Minute)
	const room = "#room"
	const owner = "jo!first@host"
	const other = "jo!other@host"
	const secret = "privatefixturevalue"
	ctx := t.Context()
	bill := func(id, ch, mask string, at time.Time) {
		t.Helper()
		if err := s.BillRequest(id, mask, ch, at); err != nil {
			t.Fatal(err)
		}
	}
	emit := func(id, kind, label, status string) {
		t.Helper()
		if err := insert(s, Event{RequestID: id, Time: before.UnixMilli(), Component: "ai", Channel: room, Name: "ai." + kind, Summary: label, Outcome: status, Detail: secret, Body: secret, Actor: secret}); err != nil {
			t.Fatal(err)
		}
	}
	find := func(mask, scope, ref, query string) []TaskRef {
		t.Helper()
		items, err := s.FindTasks(ctx, room, room, mask, "current", scope, ref, query, now, 11, 0)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	bill("private", room, owner, before)
	bill("other-room", "#else", owner, before)
	bill("current", room, owner, now)
	bill("old", room, owner, now.Add(-8*24*time.Hour))
	bill("future", room, owner, now.Add(time.Hour))
	s.Network = "two"
	bill("other-net", room, owner, before)
	s.Network = "one"
	if err := s.Remember(room, "jo", "server", before, v1.Line{MessageID: "question", Person: s.MemoryPerson(room, owner), Speaker: "Jo", Text: "Lolo make a melody"}); err != nil {
		t.Fatal(err)
	}
	if err := s.BillMention("music", owner, room, before, room, "question"); err != nil {
		t.Fatal(err)
	}
	if err := s.Remember(room, "lolo", "", before, v1.Line{MessageID: "reply", Person: "bot", ReplyTo: "question", Text: "Done"}); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"music", "question", "reply"} {
		rows := find(other, "channel", ref, "")
		if len(rows) != 1 || rows[0].ID != "music" {
			t.Fatal(ref, rows)
		}
	}
	if rows := find(other, "channel", "", "MELODY"); len(rows) != 1 || rows[0].ID != "music" {
		t.Fatal(rows)
	}
	for _, id := range []string{"private", "other-room", "other-net", "old", "current", "future"} {
		if rows := find(other, "channel", id, ""); len(rows) != 0 {
			t.Fatal(id, rows)
		}
	}
	if rows := find(other, "self", "music", ""); len(rows) != 0 {
		t.Fatal("lookalike obtained own scope", rows)
	}
	if rows := find(owner, "self", "private", ""); len(rows) != 1 {
		t.Fatal(rows)
	}
	bill("legacy", room, owner, before)
	emit("legacy", "question", "Asked Lolo", "received")
	emit("legacy", "failure", "arbitrary "+secret, secret)
	if rows := find(other, "channel", "legacy", ""); len(rows) != 1 {
		t.Fatal("public unanswered mention missing", rows)
	}
	if rows := find(other, "channel", "", secret); len(rows) != 0 {
		t.Fatal("sensitive raw-log search matched", rows)
	}
	for i := 0; i < 13; i++ {
		emit("music", "tool_start", "Running local_time", "authorized")
		emit("music", "tool_result", "local_time finished", "ok")
	}
	emit("music", "authorization", "Scope check for "+secret, secret)
	emit("music", "failure", secret, "provider_limit")
	if _, err := s.Exec(`INSERT INTO billing_calls(request,id,kind,status,prices,input,output) VALUES('music','provider','openai.chat','measured','',32,9),('music','function','function.local_time','measured','',0,0)`); err != nil {
		t.Fatal(err)
	}
	task := find(other, "channel", "music", "")[0]
	first, err := s.TaskLog(ctx, task, room, 0, now)
	if err != nil {
		t.Fatal(err)
	}
	last, err := s.TaskLog(ctx, task, room, first.Next, now)
	if err != nil {
		t.Fatal(err)
	}
	if first.ToolStarts != 13 || first.Tools["local_time"] != 13 || first.ProviderCalls != 1 || first.InputTokens != 32 || len(first.Events) != 24 || first.Next != 24 || len(last.Events) != 4 || last.Next != 0 || last.Events[3].Status != "provider_limit" || last.Events[2].Status != "unclassified" {
		t.Fatal(first, last)
	}
	data, _ := json.Marshal([]TaskActivity{first, last})
	if strings.Contains(string(data), secret) || strings.Contains(string(data), "@host") {
		t.Fatal("unfiltered log fields escaped")
	}
}

func TestFeedTaskActivityKeepsSetupInOriginChannel(t *testing.T) {
	db, err := Open(t.TempDir(), "one", "run", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	at := now.Add(-time.Minute)
	if err := db.BillRequest("setup", "mod!user@host", "#admin", at); err != nil {
		t.Fatal(err)
	}
	for _, ev := range []Event{
		{Name: "ai.tool_start", Summary: "Running manage_feed_watches", Outcome: "authorized"},
		{Name: "ai.tool_result", Summary: "Lookup finished · manage_feed_watches", Outcome: "invalid_feed"},
		{Name: "ai.tool_start", Summary: "Running read_feed", Outcome: "authorized"},
		{Name: "ai.tool_result", Summary: "Lookup finished · read_feed", Outcome: "ok"},
		{Name: "ai.tool_result", Summary: "Lookup finished · manage_feed_watches", Outcome: "x_api_not_configured"},
	} {
		ev.Time = at.UnixMilli()
		ev.Component = "ai"
		ev.Channel = "#admin"
		ev.RequestID = "setup"
		ev.Detail = "unshared source or arguments"
		if ev.Name == "ai.tool_start" {
			ev.Detail += " operation=create"
		}
		if err := insert(db, ev); err != nil {
			t.Fatal(err)
		}
	}
	log, err := db.TaskLog(t.Context(), TaskRef{ID: "setup"}, "#admin", 0, now)
	if err != nil || log.ToolStarts != 2 || log.Tools["read_feed"] != 1 || len(log.Events) != 5 || log.Events[4].Status != "x_api_not_configured" || log.Events[0].Operation != "create" || log.Events[1].Status != "invalid_feed" || log.Events[1].Tool != "manage_feed_watches" {
		t.Fatal(log, err)
	}
	other, err := db.TaskLog(t.Context(), TaskRef{ID: "setup"}, "#news", 0, now)
	if err != nil || len(other.Events) != 0 {
		t.Fatal(other, err)
	}
	b, _ := json.Marshal(log)
	if strings.Contains(string(b), "unshared") {
		t.Fatal("raw detail escaped")
	}
}

func TestPublicActivityReportsProgressAndIdentifiesDeclines(t *testing.T) {
	s, err := Open(t.TempDir(), "fixture", "run", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	const secret = "privatefixturevalue"
	for _, e := range []Event{{Name: "ai.progress", Outcome: "sent", Body: secret}, {Name: "ai.reply_recipient", Outcome: "selected", Summary: secret}, {Name: "ai.tool_result", Tool: "read_page", Outcome: "not_permitted", Summary: "Tool request declined", Detail: secret}, {Name: "ai.tool_result", Outcome: "not_permitted", Summary: "Tool request declined", Detail: "read_feed"}, {Name: "ai.tool_result", Tool: secret, Outcome: "invalid_arguments", Summary: "Tool request declined", Detail: secret}} {
		e.Time = now.UnixMilli()
		e.Component = "ai"
		e.RequestID = "id"
		e.Channel = "#room"
		if err := insert(s, e); err != nil {
			t.Fatal(err)
		}
	}
	log, err := s.TaskLog(t.Context(), TaskRef{ID: "id"}, "#room", 0, now)
	if err != nil || len(log.Events) != 5 || log.Events[0].Status != "sent" || log.Events[1].Status != "selected" || log.Events[2].Tool != "read_page" || log.Events[3].Tool != "read_feed" || log.Events[4].Tool != "" {
		t.Fatal(log, err)
	}
	data, _ := json.Marshal(log)
	if strings.Contains(string(data), secret) {
		t.Fatal("private detail in activity")
	}
}
