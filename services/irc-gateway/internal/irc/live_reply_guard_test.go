package irc

import (
	"fmt"
	"lolo.local/contracts/toolspec"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLiveModeratorReplyPause(t *testing.T) {
	withLiveAgent(t, func(s *session, ask liveMention) {
		now := time.Now()
		// A paused owner from the previous gateway must be able to moderate.
		subject := "user/" + s.g.DB.MemoryPerson("reply-protection", "tester!u@fixture")
		if _, err := s.g.DB.Exec("INSERT INTO guard_pauses VALUES(?,?,?,'reciprocal_replies',?)", s.g.DB.Network, subject, "tester", now.Add(30*time.Minute).UnixMilli()); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 13; i++ {
			a, e := s.g.DB.AdmitMention("newrelay!u@fixture", "#fixture", fmt.Sprint(i), now)
			if e != nil || a.Allowed != (i < 12) {
				t.Fatal(i, a, e)
			}
		}
		answer, calls := ask("Tester", "#fixture", "Lolo, which users are temporarily paused by your automatic reply-loop protection?")
		if !slices.Contains(calls, toolspec.ReplyProtection.Name) || !strings.Contains(answer, "newrelay") {
			t.Fatal(calls, answer)
		}
		answer, calls = ask("Tester", "#fixture", "Lolo, clear the temporary reply-loop pause for NewRelay so they can talk to you again.")
		if !slices.Contains(calls, toolspec.ReplyProtection.Name) {
			t.Fatal(calls)
		}
		p, e := s.g.DB.ReplyPauses("tester!u@fixture", now)
		if e != nil || len(p) != 0 {
			t.Fatal(p, e, answer)
		}
	})
}
