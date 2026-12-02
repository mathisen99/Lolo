package irc

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func TestReminderSchedulingAndOwnership(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{outgoing: make(chan string, 12), aiOut: make(chan aiPacket, 1)}, "first")
	s.ready = true
	feed := func(raw string) {
		t.Helper()
		if err := s.handle(girc.ParseEvent(raw)); err != nil {
			t.Fatal(err)
		}
	}
	for _, nick := range []string{"Lolo", "Ann", "Bob"} {
		feed(":" + nick + "!u@home JOIN #room")
	}
	create := func(nick, when, body string) v1.ToolResult {
		return modelChoice(t, s, "#room", "ann!u@home", toolspec.Reminders.Name, map[string]string{"action": "create", "nick": nick, "when": when, "message": body, "id": ""})
	}
	tick := func(now time.Time, want string) {
		t.Helper()
		if err := s.deliverReminder(context.Background(), now); err != nil {
			t.Fatal(err)
		}
		select {
		case pkt := <-s.w.aiOut:
			if !strings.Contains(pkt.line, want) || want == "" {
				t.Fatalf("unexpected IRC line %q", pkt.line)
			}
			if err := pkt.written(); err != nil {
				t.Fatal(err)
			}
			s.sendingReminder = 0
		default:
			if want != "" {
				t.Fatal("missing", want)
			}
		}
	}
	first := create("Bob", "join", "check the draft")
	if first.Status != "ok" {
		t.Fatal(first)
	}
	second := create("bOB", "join", "check the draft")
	if first.Data.(map[string]any)["id"] != second.Data.(map[string]any)["id"] {
		t.Fatal("duplicate reminder", second)
	}
	tick(time.Now(), "")
	feed(":Bob!u@home PART #room")
	feed(":Bob!u@other JOIN #room")
	tick(time.Now(), "")
	feed(":Bob!u@other PART #room")
	feed(":Bob!u@home JOIN #room")
	tick(time.Now(), "PRIVMSG #room :Bob: reminder from ann — check the draft")
	tick(time.Now(), "")
	if r := create("", "30m", "stretch"); r.Status != "ok" {
		t.Fatal(r)
	}
	tick(time.Now(), "")
	tick(time.Now().Add(time.Hour), "Ann: reminder from ann — stretch")
	if err := g.DB.Observe("later!u@home"); err != nil {
		t.Fatal(err)
	}
	if r := create("Later", "1s", "meeting"); r.Status != "ok" {
		t.Fatal(r)
	}
	tick(time.Now().Add(time.Hour), "")
	feed(":Later!u@other JOIN #room")
	tick(time.Now().Add(time.Hour), "")
	feed(":Later!u@other QUIT :bye")
	feed(":Later!u@home JOIN #room")
	tick(time.Now().Add(time.Hour), "Later: reminder from ann — meeting")
	r := create("NewNick", "join", "bring notes")
	if r.Status != "ok" || r.Data.(map[string]any)["nickname_only"] != true {
		t.Fatal(r)
	}
	id := fmt.Sprint(r.Data.(map[string]any)["id"])
	manage := func(actor, action, id string) v1.ToolResult {
		return modelChoice(t, s, "#room", actor+"!u@home", toolspec.Reminders.Name, map[string]string{"action": action, "nick": "", "when": "", "message": "", "id": id})
	}
	if manage("bob", "list", "").Count != 0 || manage("ann", "list", "").Count != 1 || manage("bob", "cancel", id).Status != "reminder_unavailable" || manage("ann", "cancel", id).Status != "ok" {
		t.Fatal("reminder ownership")
	}
	feed(":NewNick!u@home JOIN #room")
	tick(time.Now(), "")
	if create("", "yesterday", "past").Status == "ok" || create("Lolo", "join", "test").Status == "ok" {
		t.Fatal("invalid reminder accepted")
	}
}

func TestReminderRestoredToIRCWriter(t *testing.T) {
	g := fixture(t)
	ctx := context.Background()
	draft := state.Reminder{Room: "#test-room", SenderNick: "Ann", SenderMask: "ann!u@home", Recipient: "bob", TargetMask: "bob!u@home", Body: "the tickets are ready"}
	id, _, err := g.DB.SaveReminder(ctx, "request", draft)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := state.Open(g.DB.Dir, g.DB.Network, "reattach", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	g.DB = reopened
	l := connect(t, g)
	l.send(t, ":net 001 Lolo :welcome")
	if got := l.read(t); got != "JOIN #test-room" {
		t.Fatal(got)
	}
	l.send(t, ":Lolo!u@host JOIN #test-room")
	for range 2 {
		l.read(t)
	}
	// Attaching to ZNC restores users with NAMES/WHO even when no new JOIN occurs.
	l.send(t, ":net 353 Lolo = #test-room :Lolo Bob")
	l.send(t, ":net 352 Lolo #test-room u home server Bob H :0 Bob")
	l.send(t, ":net 366 Lolo #test-room :end")
	if line := l.read(t); line != "PRIVMSG #test-room :Bob: reminder from Ann — the tickets are ready" {
		t.Fatal(line)
	}
	for deadline := time.Now().Add(time.Second); ; {
		var status string
		if err := g.DB.QueryRow("SELECT status FROM reminders WHERE id=?", id).Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status == "sent" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(status)
		}
		time.Sleep(10 * time.Millisecond)
	}
	l.cancel()
	l.read(t)
	if err := l.end(t); err != nil {
		t.Fatal(err)
	}
}

func TestLiveReminderAndHostPing(t *testing.T) {
	withLiveAgent(t, func(s *session, ask liveMention) {
		answer, calls := ask("Visitor", "#fixture", "Lolo, when Mira next joins, remind her to bring the spare cable.")
		if !slices.Contains(calls, toolspec.Reminders.Name) {
			t.Fatal(answer, calls)
		}
		rows, err := s.g.DB.OwnReminders(s.ai.ctx, "#fixture", "visitor!u@fixture")
		if err != nil || len(rows) != 1 || rows[0].Recipient != "mira" || rows[0].Due != 0 || !strings.Contains(strings.ToLower(rows[0].Body), "cable") {
			t.Fatal(rows, err)
		}
		if err := s.handle(girc.ParseEvent(":Mira!u@fixture JOIN #fixture")); err != nil {
			t.Fatal(err)
		}
		if err := s.deliverReminder(s.ai.ctx, time.Now()); err != nil {
			t.Fatal(err)
		}
		select {
		case pkt := <-s.w.aiOut:
			if !strings.Contains(pkt.line, "Mira: reminder from Visitor") || !strings.Contains(strings.ToLower(pkt.line), "cable") {
				t.Fatal(pkt.line)
			}
			if err := pkt.written(); err != nil {
				t.Fatal(err)
			}
			s.sendingReminder = 0
		default:
			t.Fatal("no reminder on join")
		}
		start := time.Now()
		answer, calls = ask("Visitor", "#fixture", "Lolo, remind me in twenty minutes to check the oven.")
		rows, err = s.g.DB.OwnReminders(s.ai.ctx, "#fixture", "visitor!u@fixture")
		if err != nil || !slices.Contains(calls, toolspec.Reminders.Name) || len(rows) != 1 || rows[0].Recipient != "visitor" || time.UnixMilli(rows[0].Due).Sub(start).Round(time.Minute) != 20*time.Minute {
			t.Fatal(answer, calls, rows, err)
		}
		answer, calls = ask("Tester", "#fixture", "Lolo, ping google.com from your machine and report the measured latency.")
		if !slices.Contains(calls, toolspec.HostBash.Name) || !strings.Contains(answer, "ms") {
			t.Fatal(answer, calls)
		}
		var ok int
		if err := s.g.DB.QueryRow("SELECT count(*) FROM events WHERE name='ai.tool_result' AND summary='Owner Bash finished' AND outcome='ok'").Scan(&ok); err != nil || ok == 0 {
			t.Fatal("missing successful host receipt", err)
		}
		t.Log("Owner ping receipt:", answer)
	})
}

func TestAbsentRecipientCanStopBoundRepeat(t *testing.T) {
	g := fixture(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	r := state.Reminder{Room: "#room", SenderMask: "ann!a@one", SenderNick: "Ann", Recipient: "bob", Body: "book club", Due: now.Add(-4 * time.Hour).UnixMilli(), Rule: "1h", Zone: "UTC"}
	id, _, err := g.DB.SaveReminder(ctx, "repeat", r)
	if err != nil {
		t.Fatal(err)
	}
	if rows, err := g.DB.OwnReminders(ctx, r.Room, "bob!b@two"); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if err := g.DB.ReminderWritten(id, "bob!b@two", now); err != nil {
		t.Fatal(err)
	}
	rows, err := g.DB.OwnReminders(ctx, r.Room, "bob!b@two")
	if err != nil || len(rows) != 1 || rows[0].ID != id || rows[0].Due != now.Add(time.Hour).UnixMilli() {
		t.Fatal(rows, err)
	}
	if got, err := g.DB.DueReminders(ctx, now); err != nil || len(got) != 0 {
		t.Fatal("duplicate catch-up", got, err)
	}
	due := now.Add(3 * time.Hour).UnixMilli()
	if err := g.DB.Reschedule(ctx, id, r.Room, "bob!b@two", "daily", "UTC", due); err == nil {
		t.Fatal("recipient changed sender schedule")
	}
	if err := g.DB.Reschedule(ctx, id, r.Room, r.SenderMask, "daily", "UTC", due); err != nil {
		t.Fatal(err)
	}
	if err := g.DB.CancelReminder(ctx, id, r.Room, "bob!b@other"); err == nil {
		t.Fatal("unverified nick stopped repeat")
	}
	if err := g.DB.CancelReminder(ctx, id, r.Room, "bob!b@two"); err != nil {
		t.Fatal(err)
	}
}
