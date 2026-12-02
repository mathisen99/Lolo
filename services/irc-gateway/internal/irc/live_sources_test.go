package irc

import (
	"slices"
	"strings"
	"testing"
	"time"

	"lolo.local/contracts/toolspec"
)

func TestLiveAnswerSources(t *testing.T) {
	withLiveAgent(t, func(s *session, ask liveMention) {
		db := s.g.DB
		if _, err := db.Exec("DELETE FROM tool_policy WHERE network=? AND rule=?", db.Network, toolspec.Search.Name); err != nil {
			t.Fatal(err)
		}
		body, calls := ask("NewRelay", "#fixture", "Lolo, check the Go team's Go 1.18 release announcement. Which feature let programmers write functions with type parameters? Give just the answer this time, leave the link out.")
		if !slices.Contains(calls, toolspec.Search.Name) || !strings.Contains(body, "generic") || strings.Contains(body, "https://") {
			t.Fatal("research answer", body, calls)
		}
		saved, err := db.SourcesForAnswer(s.ai.ctx, "#fixture", "", time.Now())
		if err != nil || len(saved.URLs) == 0 {
			t.Fatal("missing sources on delivered reply", saved, err)
		}
		if _, err := db.Exec("INSERT INTO tool_policy VALUES(?,?,'off')", db.Network, toolspec.Search.Name); err != nil {
			t.Fatal(err)
		}
		body, calls = ask("NewRelay", "#fixture", "Lolo, where did you get that? Link me the original source you used.")
		if !slices.Contains(calls, toolspec.AnswerSources.Name) {
			t.Fatal("missing source lookup", body, calls)
		}
		for _, link := range saved.URLs {
			if strings.Contains(body, strings.ToLower(link)) {
				return
			}
		}
		t.Fatal("source missing from IRC", body, saved.URLs)
	})
}
