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
	closes := map[string]Close{}
	for _, q := range old.Quotes {
		closes[q.Symbol] = Close{"2026-11-30", q}
	}
	out := newer.Line("2026-11-30", closes, 320)
	want := "\x0303▲<0.01%\x0f \x0304▼8.33%\x0f \x0314→0.00%\x0f \x0303▲n/a\x0f \x0314?unit\x0f \x0314?close\x0f \x0303▲<0.01%\x0f \x0303▲n/a\x0f"
	if !strings.Contains(out, "ticker order | "+want+" | 4 up / 1 down / 1 flat / 2 unknown") || len(out) > 320 {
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
	line := b.Line("", nil, 390)
	if line != credit+" · regular close unavailable | "+fmt.Sprint(len(parts))+" unknown" {
		t.Fatal(line)
	}
}

func TestMixedDatesAndUnroundedLeadersUnderRelayedLimit(t *testing.T) {
	old := mustParse(t, "market close: A 100000 | B 100000 | C 100000 | D 100000 | E 10 | F 9 | G 2 | H 3")
	current := mustParse(t, "market mid: A 100001 | B 100002 | C 99999 | D 99998 | E 11 | F 9 | G 2 | H 3 | X 1")
	bases := map[string]Close{}
	for _, q := range old.Quotes {
		date := "2026-12-01"
		if q.Symbol == "B" || q.Symbol == "D" {
			date = "2026-11-27"
		}
		bases[q.Symbol] = Close{date, q}
	}
	// E is missing, leaving two very small gains that display the same percentage.
	delete(bases, "E")
	got := current.Line("2026-12-01", bases, 197)
	for _, v := range []string{"vs regular closes 2026-11-27…2026-12-01", "2 up / 2 down / 3 flat / 2 unknown", "top gain B \x0303▲<0.01%\x0f@2026-11-27", "top drop D \x0304▼<0.01%\x0f@2026-11-27"} {
		if !strings.Contains(got, v) {
			t.Fatal(v, got)
		}
	}
	if len(got) > 197 || strings.Contains(got, "ticker order") {
		t.Fatal(got)
	}
	tight := current.Line("2026-12-01", bases, 86)
	if !strings.Contains(tight, "vs regular closes 2026-11-27…2026-12-01 | ▲2 ▼2 →3 ?2") || len(tight) > 86 {
		t.Fatal(tight)
	}

}
