package irc

import (
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
)

// Explicit opt-in: publishes one original test track to Botbin for 24 hours.
func TestLiveScrimshawPlayer(t *testing.T) {
	if os.Getenv("LOLO_LIVE_SCRIMSHAW") != "1" {
		t.Skip("publishes a test track")
	}
	withLiveAgentEnv(t, []string{"BROWSERBASE_API_KEY="}, func(s *session, ask liveMention) {
		if _, err := s.g.DB.Exec("DELETE FROM tool_policy WHERE network=? AND rule=?", s.g.DB.Network, toolspec.Scrimshaw.Name); err != nil {
			t.Fatal(err)
		}
		reply, calls := ask("NewRelay", "#fixture", "Lolo, compose a short Scrimshaw tavern theme called Lantern Signal with a bright plucked melody, bass and gentle percussion. Share the playable link.")
		if !slices.Contains(calls, toolspec.Scrimshaw.Name) {
			t.Fatal(reply, calls)
		}
		var count int
		var link string
		err := s.g.DB.QueryRow("SELECT count(*), coalesce(max(url),'') FROM artifact_receipts WHERE kind=?", toolspec.Scrimshaw.Name).Scan(&count, &link)
		if err != nil || count != 1 || !v1.PageURL(link) || !strings.Contains(reply, strings.ToLower(link)) {
			t.Fatal(count, link, reply, err)
		}
		client := &http.Client{Timeout: 15 * time.Second}
		res, err := client.Get(link)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		player, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		if err != nil || res.StatusCode != http.StatusOK || !strings.Contains(string(player), `title="Scrimshaw music player"`) {
			t.Fatal("published player unavailable", res.StatusCode, err)
		}
		t.Logf("Playable Scrimshaw receipt %s", link)
	})
}
