package irc

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"lolo.local/contracts/toolspec"
	"lolo.local/irc-gateway/internal/state"
)

func TestLiveCloseListedReports(t *testing.T) {
	withLiveAgent(t, func(s *session, ask liveMention) {
		ctx, db := s.ai.ctx, s.g.DB
		if err := db.SetRole(state.Actor{Mask: "tester!u@fixture"}, "newrelay!u@fixture", "admin"); err != nil {
			t.Fatal(err)
		}
		file := func(kind, text string) int64 {
			t.Helper()
			id, err := db.SubmitReport(ctx, "seed", "tester!u@fixture", "Tester", "#fixture", kind, text)
			if err != nil {
				t.Fatal(err)
			}
			return id
		}
		first := file("bug", "The progress notice arrived after the answer.")
		feature := file("feature", "Add a calendar view.")
		second := file("bug", "An attachment lost its filename.")
		reply, calls := ask("NewRelay", "#fixture", "list all bug reports Lolo")
		if !slices.Contains(calls, toolspec.Reports.Name) || !strings.Contains(reply, fmt.Sprint(first)) || !strings.Contains(reply, fmt.Sprint(second)) {
			t.Fatal("missing referenced list", reply, calls)
		}
		later := file("bug", "The dashboard clock is slow.")
		reply, calls = ask("NewRelay", "#fixture", "Lolo close both as solved")
		if !slices.Contains(calls, toolspec.Reports.Name) || !strings.Contains(reply, "clos") {
			t.Fatal("missing close receipt", reply, calls)
		}
		open, _, err := db.ListReports(ctx, "", "open", 0)
		if err != nil || len(open) != 2 || open[0].ID != feature || open[1].ID != later {
			t.Fatal("wrong open reports", open, err)
		}
		closed, _, err := db.ListReports(ctx, "", "closed", 0)
		if err != nil || len(closed) != 2 || closed[0].ID != first || closed[1].ID != second {
			t.Fatal("wrong selection", closed, err)
		}
		t.Logf("private IRC receipt: %s", reply)
	})
}
