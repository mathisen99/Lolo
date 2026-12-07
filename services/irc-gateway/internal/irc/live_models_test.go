package irc

import (
	"lolo.local/contracts/modelpolicy"
	"lolo.local/contracts/toolspec"
	"slices"
	"strings"
	"testing"
)

func TestLiveMixedModelQuestion(t *testing.T) {
	withLiveAgent(t, func(s *session, ask liveMention) {
		if _, err := s.g.DB.Exec("DELETE FROM tool_policy WHERE rule=?", toolspec.Delegate.Name); err != nil {
			t.Fatal(err)
		}
		answer, calls := ask("Tester", "#fixture", "Lolo, use Sol medium for your answer. Delegate to two independent Luna low agents in parallel. Ask one for a benefit of drip irrigation and the other for a drawback. Give me one short sentence combining their findings.")
		var id string
		if err := s.g.DB.QueryRow("SELECT request FROM agent_runs WHERE parent='' ORDER BY rowid DESC LIMIT 1").Scan(&id); err != nil {
			t.Fatal(err)
		}
		_, agents, err := s.g.DB.AgentReport("#fixture", id, "current", "")
		if err != nil || len(agents) != 3 || !slices.Contains(calls, toolspec.Delegate.Name) {
			t.Fatalf("calls %v agents %+v error %v", calls, agents, err)
		}
		for _, a := range agents {
			want := modelpolicy.Luna
			if a.ID == "main" {
				want = modelpolicy.Sol
			}
			if a.Model != want || !strings.HasPrefix(a.ActualModel, want) || a.Status != "completed" || a.Output <= 0 {
				t.Fatalf("unexpected execution %+v", a)
			}
		}
		if !strings.Contains(answer, "irrigation") && !strings.Contains(answer, "water") {
			t.Fatalf("unexpected answer %q", answer)
		}
		t.Log("confirmed Sol and two Luna provider receipts")
		answer, calls = ask("Tester", "#fixture", "Lolo, which models actually produced the answer to my previous question, including any helpers?")
		if !slices.Contains(calls, toolspec.ModelInfo.Name) || !strings.Contains(answer, "luna") || !strings.Contains(answer, "sol") {
			t.Fatalf("historical lookup %v %q", calls, answer)
		}
	})
}
