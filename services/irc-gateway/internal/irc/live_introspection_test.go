package irc

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
)

func TestLivePublicIntrospection(t *testing.T) {
	withLiveAgent(t, func(s *session, ask liveMention) {
		if _, err := s.g.DB.Exec("DELETE FROM tool_policy WHERE network=? AND rule=?", s.g.DB.Network, toolspec.Source.Name); err != nil {
			t.Fatal(err)
		}
		body, calls := ask("NewRelay", "#fixture", "Lolo, how much recent conversation do you keep in memory? Check the actual implementation and name the file that sets the limits.")
		if !slices.Contains(calls, toolspec.Source.Name) || !strings.Contains(body, "history.go") || !strings.Contains(body, "100") || !strings.Contains(body, "30") {
			t.Fatal(body, calls)
		}
		body, calls = ask("NewRelay", "#fixture", "Lolo, for that last answer, which tools actually ran and how many times? Check the recorded activity.")
		if !slices.Contains(calls, toolspec.TaskActivity.Name) || !strings.Contains(body, "source") {
			t.Fatal(body, calls)
		}
	})
}

// Run with an operator-supplied public JSON array. Search remains an available alternative.
func TestLiveDirectFeed(t *testing.T) {
	url := os.Getenv("LOLO_LIVE_FEED_URL")
	if url == "" {
		t.Skip("requires a public feed for the direct-read replay")
	}
	withLiveAgent(t, func(s *session, ask liveMention) {
		for _, tool := range []string{toolspec.Page.Name, toolspec.Search.Name, toolspec.Python.Name, toolspec.Attachment.Name} {
			if _, err := s.g.DB.Exec("DELETE FROM tool_policy WHERE network=? AND rule=?", s.g.DB.Network, tool); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.handle(girc.ParseEvent(":Tester!u@fixture PRIVMSG #fixture :Could someone sample " + url + " and get the latest two posts?")); err != nil {
			t.Fatal(err)
		}
		for _, question := range []string{"Lolo do it fetch them", "Lolo how big is that feed."} {
			body, calls := ask("NewRelay", "#fixture", question)
			if !slices.Contains(calls, toolspec.Page.Name) || slices.Contains(calls, toolspec.Search.Name) {
				t.Fatal(calls, body)
			}
			t.Log("direct-source IRC answer", body)
			if !strings.ContainsAny(body, "0123456789") {
				t.Fatal(body)
			}
		}
	})
}
