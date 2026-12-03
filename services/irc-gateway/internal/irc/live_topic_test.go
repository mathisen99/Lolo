package irc

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
)

// Exercise topic selection with the real worker and model. All speakers,
// IRC replies and the earlier document exchange are local fixtures.
func TestLiveAgentIndependentQuestionAndFollowup(t *testing.T) {
	withLiveAgentEnv(t, []string{"BOTBIN_TOKEN=fixture", "BROWSERBASE_API_KEY="}, func(s *session, ask liveMention) {
		const room = "#fixture"
		for _, raw := range []string{
			":RiverRelay!u@fixture JOIN #fixture",
			":Reader!u@fixture JOIN #fixture",
			":Reader!u@fixture PRIVMSG #fixture :Someone said this PDF can detect AI because copying the lettering gives scrambled text.",
		} {
			if err := s.handle(girc.ParseEvent(raw)); err != nil {
				t.Fatal(err)
			}
		}
		now := time.Now()
		s.info[room].history.Add(now, v1.Line{Speaker: "Lolo", Person: "bot", AddressedTo: "Reader", Text: "I read the sample by rendering the page as an image. Copying its text layer produced nonsense.", Time: now.UTC().Format(time.RFC3339Nano)})
		answer, calls := ask("NewRelay", room, "Lolo: can you test if RiverRelay is an AI?")
		if !slices.Contains(calls, toolspec.Whois.Name) || !strings.Contains(answer, "willow") && !strings.Contains(answer, "language model") && !strings.Contains(answer, "llm") {
			t.Fatalf("expected identification from the IRC profile: %q, tools %v", answer, calls)
		}
		t.Logf("Standalone reply: %s", answer)
		for _, tangent := range []string{"pdf", "render", "copy-past", "text layer", "document", "scrambl", "font", "human test"} {
			if strings.Contains(answer, tangent) {
				t.Fatalf("unrequested document aside: %q", answer)
			}
		}
		answer, _ = ask("NewRelay", room, "Lolo, how did you manage to read that earlier when copying it failed?")
		if !strings.Contains(answer, "image") && !strings.Contains(answer, "render") && !strings.Contains(answer, "visually") {
			t.Fatalf("lost the referenced exchange: %q", answer)
		}
		if strings.Contains(answer, "ai detection") || strings.Contains(answer, "human test") {
			t.Fatalf("returned to the earlier claim after explaining the method: %q", answer)
		}
		t.Logf("Follow-up reply: %s", answer)
	}, func(command string) []string {
		if !strings.EqualFold(command, "WHOIS RiverRelay") {
			return nil
		}
		return []string{":server 311 Lolo RiverRelay u fixture * :Willow language model chatbot", ":server 318 Lolo RiverRelay :End of WHOIS"}
	})
}

// An implicit follow-up can depend on someone else's correction. The same
// conversation can then change subjects or explicitly connect the subjects.
func TestLiveAgentChangingSubjects(t *testing.T) {
	withLiveAgent(t, func(s *session, ask liveMention) {
		const room = "#fixture"
		for _, raw := range []string{
			":Dispatcher!u@fixture JOIN #fixture",
			":Crew!u@fixture JOIN #fixture",
			":Dispatcher!u@fixture PRIVMSG #fixture :Tonight's last Eastbank ferry loads at Alder Quay.",
			":Crew!u@fixture PRIVMSG #fixture :The port office just corrected that. Tonight's last Eastbank sailing is leaving from Juniper Pier.",
		} {
			if err := s.handle(girc.ParseEvent(raw)); err != nil {
				t.Fatal(err)
			}
		}
		answer, _ := ask("NewRelay", room, "Lolo, where should we wait for the last sailing tonight?")
		if !strings.Contains(answer, "juniper") {
			t.Fatalf("missed another speaker's correction: %q", answer)
		}
		t.Logf("Implicit follow-up: %s", answer)
		answer, _ = ask("NewRelay", room, "Lolo, which TCP port does the Internet Printing Protocol normally use?")
		if !strings.Contains(answer, "631") || strings.Contains(answer, "ferry") || strings.Contains(answer, "juniper") {
			t.Fatalf("unexpected answer to the new question: %q", answer)
		}
		t.Logf("Independent question: %s", answer)
		answer, _ = ask("NewRelay", room, "Lolo, how did the word port mean different things in those two conversations?")
		transport := strings.Contains(answer, "harbo") || strings.Contains(answer, "ship") || strings.Contains(answer, "ferry") || strings.Contains(answer, "maritime")
		network := strings.Contains(answer, "tcp") || strings.Contains(answer, "network") || strings.Contains(answer, "631")
		if !transport || !network {
			t.Fatalf("missed the requested connection between topics: %q", answer)
		}
		t.Logf("Requested connection: %s", answer)
	})
}
