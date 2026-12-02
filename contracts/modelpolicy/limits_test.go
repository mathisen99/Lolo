package modelpolicy

import "testing"

func TestWorkLimits(t *testing.T) {
	if p := QuestionLimits(false, Limits{}); p.Tools != 24 || p.Rounds != 12 {
		t.Fatal(p)
	}
	excessive := Limits{Children: 999, Depth: 999, Seconds: 999999, Output: 999999, Tools: 999, Rounds: 999}
	if p := QuestionLimits(false, excessive); p != OrdinaryLimits() {
		t.Fatal(p)
	}
	want := Limits{Children: 16, Depth: 4, Seconds: 1200, Output: 65536, Tools: 96, Rounds: 24}
	if p := QuestionLimits(true, excessive); p != want {
		t.Fatal(p)
	}
	if p := QuestionLimits(true, Limits{Tools: 42, Rounds: 12}); p.Tools != 42 || p.Rounds != 12 || p.Output != DefaultOutput {
		t.Fatal(p)
	}
}
