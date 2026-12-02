package irc

import (
	"regexp"
	"strings"
	"testing"
	"time"

	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/conversation"
)

// Replay each turn against the conversation that actually preceded it.
// A successful replay must not change the history for the next case.
func TestLiveAddressedDiagnosticFollowups(t *testing.T) {
	for i, askText := range []string{"Lolo great. memory usage ?", "Lolo lol ok i am asking", "Lolo hmm check memory", "Lolo now check memory"} {
		t.Run([]string{"initial", "confirmation", "retry", "service_measurement"}[i], func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			withLiveAgent(t, func(s *session, ask liveMention) {
				const ch = "#fixture"
				now := time.Now()
				id := s.g.DB.MemoryPerson(ch, "tester!u@fixture")
				h := conversation.New()
				prior := []v1.Line{
					{Speaker: "Tester", Person: id, MessageID: "u1", Text: "Lolo now you see uptime right"},
					{Speaker: "Lolo", Person: "bot", AddressedTo: "Tester", ReplyTo: "u1", MessageID: "b1", Text: "I’ve been up for 54 seconds and connected to IRC for 51 seconds."},
					{Speaker: "Tester", Person: id, MessageID: "u2", Text: "Lolo great. memory usage ?"},
					{Speaker: "Lolo", Person: "bot", AddressedTo: "Tester", ReplyTo: "u2", MessageID: "b2", Text: "I can see uptime, but it doesn’t include Lolo’s RAM usage. Ask me to run the process-memory job and I can check it live."},
					{Speaker: "Tester", Person: id, MessageID: "u3", Text: "Lolo lol ok i am asking"},
					{Speaker: "Tester", Person: id, MessageID: "u4", Text: "Lolo check your own memory usage"},
					{Speaker: "Lolo", Person: "bot", AddressedTo: "Tester", ReplyTo: "u4", MessageID: "b4", Text: "The largest host processes did not include me. I would need a per-service memory reading."},
				}
				for n, line := range prior[:[]int{2, 4, 5, 7}[i]] {
					at := now.Add(time.Duration(n-10) * time.Second)
					line.Time = at.UTC().Format(time.RFC3339Nano)
					h.Add(at, line)
				}
				s.info[ch].history = h
				answer, _ := ask("Tester", ch, askText)
				var runs int
				for deadline := time.Now().Add(time.Second); ; {
					err := s.g.DB.QueryRow("SELECT count(*) FROM events WHERE summary='Owner Bash finished' AND outcome='ok'").Scan(&runs)
					if err != nil {
						t.Fatal(err)
					}
					if runs > 0 || time.Now().After(deadline) {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
				quantity := regexp.MustCompile(`(?i)[0-9][0-9.,]*\s*(?:[kmgt](?:i?b)?\b|bytes?\b|%)`)
				if i == 3 {
					t.Logf("private service measurement: %s", answer)
					if !strings.Contains(answer, "gateway") && !strings.Contains(answer, "worker") {
						t.Fatalf("missing Lolo service evidence in %q", answer)
					}
				}
				if !strings.HasPrefix(answer, "privmsg #fixture :tester:") || runs < 1 || !quantity.MatchString(answer) {
					t.Fatalf("successful diagnostic runs=%d, answer=%q", runs, answer)
				}
			})
		})
	}
}
