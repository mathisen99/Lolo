package numerics

import (
	"fmt"
	"slices"
	"testing"
)

func TestEveryThreeDigitCode(t *testing.T) {
	for n := 0; n < 1000; n++ {
		code := fmt.Sprintf("%03d", n)
		v, ok := Lookup(code)
		if !ok || v.Code != code || v.Summary() == "" {
			t.Fatal(code)
		}
	}
	for _, s := range []string{"01", "0000", "A01", "PING", "１２３"} {
		if _, ok := Lookup(s); ok {
			t.Fatal(s)
		}
	}
	v, _ := Lookup("005")
	if v.Name != "RPL_ISUPPORT" || !slices.Contains(v.Aliases, "RPL_BOUNCE") {
		t.Fatal(v)
	}
}
