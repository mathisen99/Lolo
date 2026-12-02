package meter

import "testing"

func TestChildResearchCannotSpendCoordinatorBudget(t *testing.T) {
	b := NewBudget(7200, 8, 4)
	if !b.Tool() || !b.Tool() {
		t.Fatal("launches")
	}
	kids := b.Branches(2)
	for _, k := range kids {
		n, ok := k.reserve(3072, 0)
		if !ok || n != 1800 {
			t.Fatal(n, ok)
		}
		if !k.Tool() || !k.Tool() || k.Tool() || !k.Round() || k.Round() {
			t.Fatal("branch exceeded allocation")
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
