package toolspec

import (
	"slices"
	"testing"
)

func TestInspectionGrantsFollowDefinitions(t *testing.T) {
	for _, role := range []string{"normal", "admin", "owner"} {
		grants := Policy{}.Grants(role)
		review := ReviewGrants(grants)
		for _, d := range All {
			want := grants.Has(d.Name, "") && (!d.Mutation || len(d.ReadOnlyActions) > 0)
			if want && d.Mutation && slices.ContainsFunc(d.Operations, func(op Operation) bool { return slices.Contains(d.ReadOnlyActions, op.Name) }) {
				want = slices.ContainsFunc(d.ReadOnlyActions, func(action string) bool { return grants.Has(d.Name, action) })
			}
			if review.Has(d.Name, "") != want {
				t.Errorf("%s %s: review mismatch", role, d.Name)
			}
			for _, op := range review[d.Name] {
				if !grants.Has(d.Name, op) {
					t.Errorf("%s gained %s.%s", role, d.Name, op)
				}
			}
		}
		if !review.Has(Attachment.Name, "") || !review.Has(Files.Name, "import") || review.Has(Files.Name, "publish") || review.Has(Image.Name, "") || review.Has(HostBash.Name, "") {
			t.Fatal("incorrect inspection access", role)
		}
	}
}
