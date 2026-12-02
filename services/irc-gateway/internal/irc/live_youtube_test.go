package irc

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
)

// Opt-in end-to-end check, using a synthetic IRC session and Google's public data.
func TestLiveAgentYouTube(t *testing.T) {
	if os.Getenv("YOUTUBE_API_KEY") == "" {
		t.Skip("set YouTube key and live worker to run")
	}
	withLiveAgent(t, func(s *session, ask liveMention) {
		for _, name := range []string{toolspec.YouTubeLookup.Name, toolspec.YouTubeComments.Name} {
			if _, err := s.g.DB.Exec("DELETE FROM tool_policy WHERE network=? AND rule=?", s.g.DB.Network, name); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.handle(girc.ParseEvent(":Reader!u@fixture JOIN #fixture")); err != nil {
			t.Fatal(err)
		}
		answer, calls := ask("Reader", "#fixture", "Lolo, what is the exact title of https://youtu.be/jNQXAC9IVRw and what is one thing people are saying in the public comments? Check both on YouTube.")
		if !slices.Contains(calls, toolspec.YouTubeLookup.Name) || !slices.Contains(calls, toolspec.YouTubeComments.Name) || !strings.Contains(strings.ToLower(girc.StripRaw(answer)), "me at the zoo") {
			t.Fatalf("missing verified lookup; tools used %v, fixture reply %q", calls, answer)
		}
		for _, method := range []string{"videos", "commentThreads"} {
			var n int
			if err := s.g.DB.QueryRow("SELECT COUNT(*) FROM billing_calls WHERE kind=? AND status='measured' AND units=1", "youtube."+method).Scan(&n); err != nil || n == 0 {
				t.Fatalf("missing successful %s receipt: %v", method, err)
			}
		}
	})
}
