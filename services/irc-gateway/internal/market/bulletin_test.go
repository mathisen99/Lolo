package market

import (
	"fmt"
	"strings"
	"testing"
)

func mustParse(t *testing.T, body string) Bulletin {
	t.Helper()
	b, ok := Parse(body)
	if !ok {
		t.Fatal(body)
	}
	return b
}

func TestDecimalPricesUnitsAndDirections(t *testing.T) {
	old := mustParse(t, "market close: BTC $0009.00010 | BRK.B 4.500 EUR | FLAT ¥8 | ZERO 0 | SWAP GBP 12 | TINY 200000.111 | NEG -2")
	newer := mustParse(t, "market open: BTC $09.00015 | BRK.B EUR 4.125 | FLAT ¥8.00 | ZERO 0.1 | SWAP USD 13 | NEW 3 | TINY 200000.112 | NEG -1")
	closes := map[string]Quote{}
	for _, q := range old.Quotes {
		closes[q.Symbol] = q
	}
	out := newer.Line(closes, 320)
	want := "| BTC \x0303▲<0.01%\x0f BRK.B \x0304▼8.33%\x0f FLAT \x0314→0.00%\x0f ZERO \x0303▲n/a\x0f SWAP \x0314?unit\x0f NEW \x0314?close\x0f TINY \x0303▲<0.01%\x0f NEG \x0303▲n/a\x0f | 4 up / 1 down / 1 flat / 2 unknown"
	if out != want {
		t.Fatal(out)
	}
	if !old.Same(mustParse(t, "market close: NEG -2 | TINY 200000.1110 | ZERO 0.00 | FLAT ¥8 | BRK.B EUR 4.5 | BTC $9.0001 | SWAP 12 GBP")) {
		t.Fatal("format replay")
	}
	for _, bad := range []string{"market close:", "market closing: A 1", "market close: X 2 | X 3", "market close: A NaN", "market close: X €1 USD", "market close: A 1e4", "market close: X 1 |", "market close: A 1\r\n", "market close: X 0x10", "market close: A +"} {
		if _, ok := Parse(bad); ok {
			t.Fatal(bad)
		}
	}
}

func TestFullSizeBulletinSummarizesEveryPosition(t *testing.T) {
	var parts []string
	// Fill the parser's actual 510-byte cap with the shortest distinct tickers.
	for _, k := range "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789^" {
		parts = append(parts, string(k)+" 1")
	}
	for i := 0; ; i++ {
		extra := fmt.Sprintf("%02d 1", i)
		if len("market mid: ")+len(strings.Join(parts, "|"))+1+len(extra) > 510 {
			break
		}
		parts = append(parts, extra)
	}
	body := "market mid: " + strings.Join(parts, "|")
	body += strings.Repeat(" ", 510-len(body))
	b := mustParse(t, body)
	if len(b.Quotes) < 100 {
		t.Fatal(len(b.Quotes))
	}
	line := b.Line(nil, 390)
	if line != "| "+fmt.Sprint(len(parts))+" unknown" {
		t.Fatal(line)
	}
}

func TestLineByteLimits(t *testing.T) {
	old := mustParse(t, "market close: ANT 100")
	current := mustParse(t, "market mid: ANT 100.93")
	closes := map[string]Quote{"ANT": old.Quotes[0]}
	const colored = "| ANT \x0303▲0.93%\x0f | 1 up"
	const plain = "| ANT ▲0.93% | 1 up"
	const totals = "| 1 up"
	for _, tc := range []struct {
		limit int
		want  string
	}{
		{len(colored), colored},
		{len(colored) - 1, plain},
		{len(plain), plain},
		{len(plain) - 1, totals},
		{len(totals), totals},
		{len(totals) - 1, ""},
	} {
		if got := current.Line(closes, tc.limit); got != tc.want {
			t.Errorf("limit %d: got %q, want %q", tc.limit, got, tc.want)
		}
	}
}
