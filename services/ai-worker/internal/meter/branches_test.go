package meter

import "testing"

func TestChildResearchCannotSpendCoordinatorBudget(t *testing.T) {
	b := NewBudget(7200, 8, 4)
	for range 2 {
		if !b.Tool() {
			t.Fatal("expected a research launch")
		}
	}
	kids := b.Branches(2)
	for _, k := range kids {
		n, ok := k.reserve(3072, 0)
		if !ok || n != 1800 {
			t.Fatal(n, ok)
		}
		if got := [3]bool{k.Tool(), k.Tool(), k.Tool()}; got != [3]bool{true, true, false} {
			t.Fatalf("tool reservations: %v", got)
		}
		if got := [2]bool{k.Round(), k.Round()}; got != [2]bool{true, false} {
			t.Fatalf("round reservations: %v", got)
		}
	}
	if tokens, tools, rounds := b.Available(); tokens != 3600 || tools != 2 || rounds != 2 {
		t.Fatal(tokens, tools, rounds)
	}
	// One branch leaves some unused tokens, the other has uncertain usage.
	kids[0].refund(1200)
	for _, k := range kids {
		b.Reclaim(k)
	}
	if tokens, tools, rounds := b.Available(); tokens != 4800 || tools != 2 || rounds != 2 {
		t.Fatal(tokens, tools, rounds)
	}
}
