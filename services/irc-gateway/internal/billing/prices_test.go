package billing

import (
	v1 "lolo.local/contracts/v1"
	"testing"
)

func TestPublishedTokenRates(t *testing.T) {
	for _, tc := range []struct {
		label   string
		meter   v1.TokenMeter
		dollars string
		known   bool
	}{
		{"cache split and reasoning", v1.TokenMeter{Model: "gpt-6.2-sol", Input: 10000, Cached: 4000, Write30m: 2000, Write12h: 1000, Output: 1000, Reasoning: 900}, "0.0264", true},
		{"Astra 6.3 cache and reasoning", v1.TokenMeter{Model: "gpt-6.3-astra", Input: 10000, Cached: 4000, Write30m: 2000, Write12h: 1000, Output: 1000, Reasoning: 900}, "0.1056", true},
		{"Astra 6.3 long request", v1.TokenMeter{Model: "gpt-6.3-astra", Input: 272001, Output: 1000}, "4.412016", true},
		{"Luna cached input", v1.TokenMeter{Model: "gpt-6-luna-2026-05-18", Input: 10000, Cached: 4000, Write30m: 2000, Write12h: 1000, Output: 1000}, "0.00134", true},
		{"Terra cached input", v1.TokenMeter{Model: "gpt-6.1-terra", Input: 10000, Cached: 4000, Write30m: 2000, Write12h: 1000, Output: 1000}, "0.0132", true},
		{"threshold", v1.TokenMeter{Model: "gpt-6.2-sol", Input: 272000, Output: 1000}, "0.554", true},
		{"long request", v1.TokenMeter{Model: "gpt-6.2-sol", Input: 272001, Output: 1000}, "1.103004", true},
		{"image", v1.TokenMeter{Model: "gpt-image-2.6-flare", Image: true, Input: 200, TextInput: 100, ImageInput: 100, Output: 823}, "0.02599", true},
		{"unpriced", v1.TokenMeter{Model: "future-model", Input: 15}, "0.00", false},
		{"impossible cache", v1.TokenMeter{Model: "gpt-6.2-sol", Input: 15, Cached: 14, Write30m: 3}, "0.00", false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			n, ok := Tokens(tc.meter)
			if ok != tc.known || USD(n) != tc.dollars {
				t.Fatalf("%s, known=%v", USD(n), ok)
			}
		})
	}
}
