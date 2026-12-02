// Package billing values measured usage at published global Standard API list prices.
package billing

import (
	"fmt"
	"lolo.local/contracts/modelpolicy"
	v1 "lolo.local/contracts/v1"
	"regexp"
	"strings"
)

// https://developers.openai.com/api/docs/pricing
// https://developers.openai.com/api/docs/models/gpt-6.2-sol
// https://developers.openai.com/api/docs/guides/prompt-caching
// https://developers.openai.com/api/docs/guides/image-generation
const PriceVersion = modelpolicy.PriceVersion
const SearchNanoUSD int64 = 10_000_000

var snapshot = regexp.MustCompile(`-\d{4}-\d{2}-\d{2}$`)

func USD(n int64) string {
	s := fmt.Sprintf("%d.%09d", n/1_000_000_000, n%1_000_000_000)
	s = strings.TrimRight(s, "0")
	if strings.HasSuffix(s, ".") {
		return s + "00"
	}
	if len(s)-strings.IndexByte(s, '.') == 2 {
		return s + "0"
	}
	return s
}

// One dollar per million tokens is exactly 1,000 nanodollars per token.
func Tokens(t v1.TokenMeter) (int64, bool) {
	for _, n := range []int64{t.Input, t.Output, t.Cached, t.Write30m, t.Write12h, t.Reasoning, t.TextInput, t.ImageInput} {
		if n < 0 || n > 10_000_000 {
			return 0, false
		}
	}
	if t.Cached+t.Write30m+t.Write12h > t.Input || t.Reasoning > t.Output || t.Partial {
		return 0, false
	}
	if t.Model == v1.NewsModel && !t.Image && t.Output == 0 && t.Cached == 0 && t.Write30m == 0 && t.Write12h == 0 {
		return t.Input * v1.NewsNanoPerToken, true
	}
	m := snapshot.ReplaceAllString(t.Model, "")
	if t.Image {
		if (m != "gpt-image-2.6-flare" && m != "gpt-image-2.6-sunburst") || t.TextInput+t.ImageInput != t.Input {
			return 0, false
		}
		return t.TextInput*5000 + t.ImageInput*8000 + t.Output*30000, true
	}
	if t.Tier != "" && t.Tier != "default" && t.Tier != "standard" {
		return 0, false
	}
	if m == "gpt-6.1-sol" {
		m = modelpolicy.Sol
	}
	rates, ok := modelpolicy.Price(m)
	if !ok {
		return 0, false
	}
	base, cache, output := rates.Input, rates.Cached, rates.Output
	if t.Input > 272000 {
		base *= 2
		cache *= 2
		output = output * 3 / 2
	}
	fresh := t.Input - t.Cached - t.Write30m - t.Write12h
	return fresh*base + t.Cached*cache + t.Write30m*(base*5/4) + t.Write12h*(base*5/2) + t.Output*output, true
}
