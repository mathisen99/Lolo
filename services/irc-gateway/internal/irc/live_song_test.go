package irc

import (
	"os"
	"slices"
	"strings"
	"testing"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
)

// Explicit opt-in: this sends one music generation to the operator's Suno account.
func TestLiveSunoSong(t *testing.T) {
	if os.Getenv("LOLO_LIVE_SUNO_SONG") != "1" {
		t.Skip("paid provider fixture")
	}
	withLiveAgentEnv(t, []string{"BROWSERBASE_API_KEY="}, func(s *session, ask liveMention) {
		if _, err := s.g.DB.Exec("DELETE FROM tool_policy WHERE network=? AND rule=?", s.g.DB.Network, toolspec.Song.Name); err != nil {
			t.Fatal(err)
		}
		reply, calls := ask("NewRelay", "#fixture", "Lolo, create a 20-second instrumental chiptune called Midnight on IRC, with a dial-up arpeggio and a warm bass line. Link me the song.")
		if !slices.Contains(calls, toolspec.Song.Name) {
			t.Fatal(reply, calls)
		}
		t.Log(reply)
		rows, err := s.g.DB.Query("SELECT url FROM artifact_receipts WHERE network=? AND kind=? ORDER BY url", s.g.DB.Network, toolspec.Song.Name)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var hosted []string
		for rows.Next() {
			var link string
			if err := rows.Scan(&link); err != nil {
				t.Fatal(err)
			}
			if !v1.ViewerURL(link) || !strings.Contains(reply, strings.ToLower(link)) {
				t.Fatalf("take did not reach IRC as a Botbin link: %s", link)
			}
			hosted = append(hosted, link)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if len(hosted) != 2 || hosted[0] == hosted[1] {
			t.Fatalf("wanted two distinct Botbin takes, got %v", hosted)
		}
		t.Logf("Botbin takes: %s", strings.Join(hosted, " "))
	})
}
