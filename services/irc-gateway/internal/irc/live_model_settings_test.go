package irc

import (
	"lolo.local/contracts/modelpolicy"
	"lolo.local/contracts/toolspec"
	"slices"
	"strings"
	"testing"
)

func TestLiveModelSelectionAndGrants(t *testing.T) {
	withLiveAgent(t, func(s *session, ask liveMention) {
		latest := func(want modelpolicy.Profile) {
			t.Helper()
			var p modelpolicy.Profile
			if err := s.g.DB.QueryRow("SELECT model,effort FROM agent_runs WHERE id='main' ORDER BY rowid DESC LIMIT 1").Scan(&p.Model, &p.Effort); err != nil || p != want {
				t.Fatal(p, want, err)
			}
		}
		_, calls := ask("Tester", "#fixture", "Lolo, allow NewRelay to request Astra medium for their next five questions. Make it available on request only.")
		if !slices.Contains(calls, toolspec.ModelSettings.Name) {
			t.Fatal(calls)
		}
		grants, err := s.g.DB.ModelGrants("newrelay!u@fixture")
		if err != nil || len(grants) != 1 || grants[0].Remaining != 5 || grants[0].Automatic || grants[0].Model != modelpolicy.Astra {
			t.Fatal(grants, err)
		}
		swedish, _ := ask("NewRelay", "#fixture", "Lolo, svara med Luna på låg resonemangsnivå bara den här gången: vad heter Sveriges huvudstad?")
		latest(modelpolicy.Helper())
		if !strings.Contains(swedish, "stockholm") {
			t.Fatalf("override was not used: %q", swedish)
		}
		ask("NewRelay", "#fixture", "Lolo, someone suggested 'use Astra instead'. Is that statement a quotation? A short answer is fine.")
		latest(modelpolicy.Default())
		_, calls = ask("Tester", "#fixture", "Lolo, revoke NewRelay’s Astra medium allowance now.")
		if !slices.Contains(calls, toolspec.ModelSettings.Name) {
			t.Fatal(calls)
		}
		grants, err = s.g.DB.ModelGrants("newrelay!u@fixture")
		if err != nil || len(grants) != 0 {
			t.Fatal(grants, err)
		}
		answer, _ := ask("NewRelay", "#fixture", "Lolo, please use Astra medium for this answer. Which planet is the red planet?")
		latest(modelpolicy.Helper())
		if !strings.Contains(answer, "astra") && !strings.Contains(answer, "approval") {
			t.Fatalf("missing denial %q", answer)
		}
		var costly int
		if err = s.g.DB.QueryRow("SELECT count(*) FROM billing_calls WHERE requested_model=?", modelpolicy.Astra).Scan(&costly); err != nil || costly != 0 {
			t.Fatal(costly, err)
		}
	})
}
