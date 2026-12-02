package irc

import (
	"os"
	"regexp"
	"slices"
	"testing"

	"lolo.local/contracts/toolspec"
)

// Explicit opt-in: this sends one music generation to the operator's Suno account.
func TestLiveSunoSong(t *testing.T) {
	if os.Getenv("LOLO_LIVE_SUNO_SONG") != "1" {
		t.Skip("paid provider fixture")
	}
	withLiveAgent(t, func(s *session, ask liveMention) {
		if _, err := s.g.DB.Exec("DELETE FROM tool_policy WHERE network=? AND rule=?", s.g.DB.Network, toolspec.Song.Name); err != nil {
			t.Fatal(err)
		}
		reply, calls := ask("NewRelay", "#fixture", "Lolo, create a 20-second instrumental chiptune called Midnight on IRC, with a dial-up arpeggio and a warm bass line. Link me the song.")
		if !slices.Contains(calls, toolspec.Song.Name) || !regexp.MustCompile(`https://botbin\.net/[^\s]+`).MatchString(reply) {
			t.Fatal(reply, calls)
		}
		t.Log(reply)
	})
}
