package state

import (
	"errors"
	"fmt"
	"testing"
	"time"

	v1 "lolo.local/contracts/v1"
)

func TestReplyLoopSurvivesRestartAndSilentlyExpires(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, "libera", "test", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	now := time.Now()
	mask := "newbot!id@host"
	room := "#test"
	admit := func(msg string, at time.Time) Admission {
		t.Helper()
		a, e := s.AdmitMention(mask, room, msg, at)
		if e != nil {
			t.Fatal(e)
		}
		return a
	}
	// Space the messages out to isolate the reciprocal guard from the burst window.
	for i := 0; i < 6; i++ {
		ts := now.Add(time.Duration(i) * time.Minute)
		id := fmt.Sprint(i)
		if a := admit(id, ts); !a.Allowed {
			t.Fatal(i, a)
		}
		if a := admit(id, ts); a.Allowed || a.Tripped {
			t.Fatal("duplicate", a)
		}
		if err = s.DeliveredTo(mask, room, id, ts.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if err = s.DeliveredTo(mask, room, id, ts.Add(2*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	s, err = Open(dir, "libera", "resumed", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	tripped := now.Add(6 * time.Minute)
	if a := admit("trip", tripped); a.Allowed || !a.Tripped || a.Reason != "reciprocal_replies" || a.Pairs != 6 || a.Span != 6*time.Minute-time.Second {
		t.Fatal(a)
	}
	a, err := s.AdmitMention(mask, "#other", "cross", tripped.Add(29*time.Minute))
	if err != nil || a.Allowed || a.Tripped {
		t.Fatal(a, err)
	}
	a, err = s.AdmitMention("newbot!other@host", room, "different-mask", tripped.Add(31*time.Minute))
	if err != nil || !a.Allowed {
		t.Fatal(a, err)
	}
	if a := admit("before-expiry", tripped.Add(actorQuiet-time.Second)); a.Allowed {
		t.Fatal(a)
	}
	if a := admit("expired", tripped.Add(actorQuiet)); !a.Allowed {
		t.Fatal(a)
	}
}
func TestMentionBurstModeratorAndRoomScopes(t *testing.T) {
	s, err := Open(t.TempDir(), "net", "run", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	mask := "speaker!a@host"
	for i := 0; i <= burstPerMinute; i++ {
		a, e := s.AdmitMention(mask, fmt.Sprintf("#r%d", i), fmt.Sprint(i), now)
		if e != nil || a.Allowed != (i < burstPerMinute) || i == burstPerMinute && a.Reason != "mention_burst" {
			t.Fatal(i, a, e)
		}
	}
	actor := Actor{Mask: "mod!u@host"}
	if err = s.ClearReplyPause(actor, mask); !errors.Is(err, ErrDenied) {
		t.Fatal(err)
	}
	if _, err = s.Exec("INSERT INTO users VALUES(?,?,'admin')", s.Network, actor.Mask); err != nil {
		t.Fatal(err)
	}
	pauses, err := s.ReplyPauses(actor.Mask, now)
	if err != nil || len(pauses) != 1 {
		t.Fatal(pauses, err)
	}
	if err = s.ClearReplyPause(actor, mask); err != nil {
		t.Fatal(err)
	}
	if a, e := s.AdmitMention(mask, "#r", "again", now); e != nil || !a.Allowed {
		t.Fatal(a, e)
	}
	for i := 0; i <= 24; i++ {
		a, e := s.AdmitMention(fmt.Sprintf("relay%d!u@host", i), "#crowd", fmt.Sprint(i), now)
		if e != nil || a.Allowed != (i < 24) || i == 24 && (!a.Room || a.Reason != "channel_burst") {
			t.Fatal(i, a, e)
		}
	}
	if a, e := s.AdmitMention("m!u@host", "#another", "unrelated", now); e != nil || !a.Allowed {
		t.Fatal(a, e)
	}
}

func TestTwelvePairsWithinHalfAnHour(t *testing.T) {
	s, err := Open(t.TempDir(), "net", "run", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	mask := "relay!u@host"
	for i := 0; i <= 12; i++ {
		at := now.Add(time.Duration(i) * 2 * time.Minute)
		id := fmt.Sprint(i)
		a, e := s.AdmitMention(mask, "#room", id, at)
		if e != nil || a.Allowed != (i < 12) || i == 12 && (a.Reason != "reciprocal_replies" || a.Pairs != 12 || a.Span != 24*time.Minute-time.Second) {
			t.Fatal(i, a, e)
		}
		if a.Allowed {
			if e = s.DeliveredTo(mask, "#room", id, at.Add(time.Second)); e != nil {
				t.Fatal(e)
			}
		}
	}
}

func TestOwnerReciprocalPauseAndFloodProtection(t *testing.T) {
	s, err := Open(t.TempDir(), "net", "run", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const owner = "tester!u@verified"
	const other = "tester!u@different"
	const room = "#test"
	now := time.Now()
	if _, err = s.Exec("INSERT INTO users VALUES(?,?,'owner')", s.Network, owner); err != nil {
		t.Fatal(err)
	}
	for _, mask := range []string{owner, other} {
		subject := "user/" + s.MemoryPerson("reply-protection", mask)
		if _, err = s.Exec("INSERT INTO guard_pauses VALUES(?,?,?,'reciprocal_replies',?)", s.Network, subject, "tester", now.Add(actorQuiet).UnixMilli()); err != nil {
			t.Fatal(err)
		}
		paused, err := s.ReplyPaused(mask, room, now)
		if err != nil || paused != (mask == other) {
			t.Fatal(mask, paused, err)
		}
	}
	if pauses, err := s.ReplyPauses(owner, now); err != nil || len(pauses) != 1 {
		t.Fatal(pauses, err)
	}
	if a, err := s.AdmitMention(other, room, "other", now); err != nil || a.Allowed {
		t.Fatal(a, err)
	}

	// A conversation long enough to trip both reciprocal counters.
	for i := 0; i < 15; i++ {
		at, id := now.Add(time.Duration(i)*time.Minute), fmt.Sprint(i)
		if a, err := s.AdmitMention(owner, room, id, at); err != nil || !a.Allowed {
			t.Fatal(i, a, err)
		}
		if err := s.DeliveredTo(owner, room, id, at.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if a, err := s.AdmitMention(owner, room, id, at.Add(2*time.Second)); err != nil || a.Reason != "duplicate_message" {
			t.Fatal(a, err)
		}
	}
	at := now.Add(time.Hour)
	for i := 0; i <= burstPerMinute; i++ {
		a, err := s.AdmitMention(owner, room, fmt.Sprintf("burst%d", i), at)
		if err != nil || a.Allowed != (i < burstPerMinute) || (i == burstPerMinute && a.Reason != "mention_burst") {
			t.Fatal(i, a, err)
		}
	}
	if paused, err := s.ReplyPaused(owner, room, at); err != nil || !paused {
		t.Fatal(paused, err)
	}
}

func TestReciprocalChainEndsBetweenConversations(t *testing.T) {
	for _, interrupted := range []bool{false, true} {
		s, err := Open(t.TempDir(), "net", "run", "#test-room")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		const room, mask = "#test", "speaker!u@host"
		now := time.Now()
		for i := 0; i < 16; i++ {
			id := fmt.Sprint(i)
			a, err := s.AdmitMention(mask, room, id, now)
			if err != nil || !a.Allowed {
				t.Fatal(interrupted, i, a, err)
			}
			if err := s.DeliveredTo(mask, room, id, now.Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			if interrupted {
				line := v1.Line{MessageID: id, Speaker: "Other", Person: s.MemoryPerson(room, "other!u@host"), Text: "Another conversation"}
				if err := s.Remember(room, "other", "", now.Add(2*time.Second), line); err != nil {
					t.Fatal(err)
				}
				now = now.Add(2 * time.Minute)
			} else {
				now = now.Add(time.Hour)
			}
		}
	}
}

// Replay the observed channel timings with an ordinary identity, including
// two mentions that produced silence and the first follow-up after the gap.
func TestOneFollowupAfterSeparateConversations(t *testing.T) {
	s, err := Open(t.TempDir(), "net", "run", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const room, mask = "#test", "speaker!id@host"
	if _, err := s.Exec("INSERT INTO guard_turns VALUES(?,?,?,?,?,0,5,11)", s.Network, s.MemoryPerson("reply-protection", mask), room, "legacy", time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	stamp := func(clock string) time.Time {
		t.Helper()
		at, err := time.Parse("2006-01-02 15:04:05", "2026-11-29 "+clock)
		if err != nil {
			t.Fatal(err)
		}
		return at
	}
	for _, turn := range [][2]string{
		{"19:43:42", "19:43:53"}, {"19:44:44", "19:44:57"}, {"19:45:39", "19:45:44"}, {"19:45:56", "19:46:01"},
		{"20:13:03", "20:13:08"}, {"20:13:26", "20:13:37"}, {"20:13:51", ""}, {"20:14:37", ""},
		{"20:35:05", "20:35:16"}, {"20:35:27", "20:35:30"}, {"20:55:38", "20:56:26"},
		{"20:57:16", "20:57:29"}, {"20:58:10", "20:58:15"}, {"21:14:12", "21:14:23"}, {"21:14:42", ""},
	} {
		a, err := s.AdmitMention(mask, room, turn[0], stamp(turn[0]))
		if err != nil || !a.Allowed {
			t.Fatal(turn, a, err)
		}
		if turn[1] != "" {
			if err := s.DeliveredTo(mask, room, turn[0], stamp(turn[1])); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestLoopRequiresAlternatingDistinctReplies(t *testing.T) {
	for _, test := range []string{"extra mention", "extra delivery"} {
		t.Run(test, func(t *testing.T) {
			s, err := Open(t.TempDir(), "net", "test", "#test-room")
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			const mask, room = "speaker!u@host", "#room"
			start := time.Now()
			for i := 0; i < 12; i++ {
				now := start.Add(time.Duration(i) * time.Minute)
				id := fmt.Sprint(i)
				if i%3 == 0 && test == "extra delivery" {
					if err := s.DeliveredTo(mask, room, "extra"+id, now.Add(-time.Second)); err != nil {
						t.Fatal(err)
					}
				}
				if a, err := s.AdmitMention(mask, room, id, now); err != nil || !a.Allowed {
					t.Fatal(i, a, err)
				}
				if i%3 == 0 && test == "extra mention" {
					if a, err := s.AdmitMention(mask, room, "extra"+id, now.Add(time.Second)); err != nil || !a.Allowed {
						t.Fatal(i, a, err)
					}
				}
				if err := s.DeliveredTo(mask, room, id, now.Add(2*time.Second)); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
