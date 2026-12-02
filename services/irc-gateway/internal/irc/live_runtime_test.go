package irc

import (
	"slices"
	"strings"
	"testing"
	"time"

	"lolo.local/contracts/toolspec"
)

func TestLiveOwnerMemoryAndPublicUptime(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	withLiveAgent(t, func(s *session, ask liveMention) {
		s.g.started = time.Now().Add(-2 * time.Hour)
		s.registeredAt = time.Now().Add(-12 * time.Minute)
		answer, calls := ask("Visitor", "#fixture", "Lolo, how long have you been running and how long has this IRC session been connected?")
		if !slices.Contains(calls, toolspec.BotStatus.Name) || !strings.Contains(answer, "12") || slices.Contains(calls, toolspec.HostBash.Name) {
			t.Fatal(calls, answer)
		}
		answer, calls = ask("Tester", "#fixture", "Lolo check the memory usage on your machine, how much RAM is available?")
		if !slices.Contains(calls, toolspec.HostBash.Name) || !strings.Contains(answer, "b") {
			t.Fatal(calls, answer)
		}
		var successes int
		if err := s.g.DB.QueryRow("SELECT count(*) FROM events WHERE name='ai.tool_result' AND summary='Owner Bash finished' AND outcome='ok'").Scan(&successes); err != nil || successes == 0 {
			t.Fatal("missing successful host receipt", successes, err)
		}
	})
}
