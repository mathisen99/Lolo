// Package market reads stylometer's delimited quote bulletins and renders IRC recaps.
package market

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"unicode/utf8"
)

const credit = "\x02stylometer moves\x02"

var heading = regexp.MustCompile("^(market|premarket|afterhours) (open|mid|close)$")
var symbol = regexp.MustCompile("^[A-Z0-9^][A-Z0-9.^=_/-]{0,15}$")
var amount = regexp.MustCompile("^[+-]?[0-9]{1,18}(?:\\.[0-9]{1,12})?$")
var currencyCode = regexp.MustCompile("^[A-Z]{3}$")

type Quote struct {
	Symbol, Unit string
	value        *big.Rat
}

type Bulletin struct {
	Session string
	Quotes  []Quote
}

func Parse(body string) (Bulletin, bool) {
	if len(body) > 510 || strings.ContainsAny(body, "\x00\r\n\x01") {
		return Bulletin{}, false
	}
	label, parts, ok := strings.Cut(body, ":")
	if !ok || !heading.MatchString(label) {
		return Bulletin{}, false
	}
	b := Bulletin{Session: label}
	seen := make(map[string]bool)
	for part := range strings.SplitSeq(parts, "|") {
		f := strings.Fields(part)
		if len(f) < 2 || len(f) > 3 || !symbol.MatchString(f[0]) || seen[f[0]] {
			return Bulletin{}, false
		}
		price, unit := f[1], ""
		if len(f) == 3 {
			switch {
			case currencyCode.MatchString(f[1]):
				unit, price = f[1], f[2]
			case currencyCode.MatchString(f[2]):
				unit = f[2]
			default:
				return Bulletin{}, false
			}
		} else if first, _ := utf8.DecodeRuneInString(price); strings.ContainsRune("$€£¥", first) {
			unit = string(first)
			price = strings.TrimPrefix(price, unit)
		}
		if !amount.MatchString(price) {
			return Bulletin{}, false
		}
		whole, fraction, _ := strings.Cut(price, ".")
		digits, _ := new(big.Int).SetString(whole+fraction, 10)
		divisor := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(len(fraction))), nil)
		v := new(big.Rat).SetFrac(digits, divisor)
		seen[f[0]] = true
		b.Quotes = append(b.Quotes, Quote{Symbol: f[0], Unit: unit, value: v})
	}
	return b, true
}

// Same compares the structured quotes without depending on decimal spelling or source ordering.
func (b Bulletin) Same(other Bulletin) bool {
	if b.Session != other.Session || len(b.Quotes) != len(other.Quotes) {
		return false
	}
	index := make(map[string]Quote, len(other.Quotes))
	for _, q := range other.Quotes {
		index[q.Symbol] = q
	}
	for _, q := range b.Quotes {
		p, ok := index[q.Symbol]
		if !ok || p.Unit != q.Unit || p.value.Cmp(q.value) != 0 {
			return false
		}
	}
	return true
}

type Close struct {
	Date  string
	Quote Quote
}

// A missing percentage can still have a direction when the close was zero or negative.
type movement struct {
	cell       string
	direction  int
	comparable bool
	percent    *big.Rat // Signed and unrounded for selecting the largest moves.
}

func change(q Quote, base Close) movement {
	if base.Date == "" {
		return movement{cell: "\x0314?close\x0f"}
	}
	if q.Unit != base.Quote.Unit {
		return movement{cell: "\x0314?unit\x0f"}
	}
	delta := new(big.Rat).Sub(q.value, base.Quote.value)
	m := movement{direction: delta.Sign(), comparable: true}
	arrow := "\x0314→"
	switch m.direction {
	case 1:
		arrow = "\x0303▲"
	case -1:
		arrow = "\x0304▼"
	}
	magnitude := "n/a"
	if base.Quote.value.Sign() > 0 {
		m.percent = new(big.Rat).Quo(delta, base.Quote.value)
		m.percent.Mul(m.percent, big.NewRat(100, 1))
		rounded := new(big.Rat).Abs(m.percent).FloatString(2)
		if rounded == "0.00" && m.direction != 0 {
			rounded = "<0.01"
		}
		magnitude = rounded + "%"
	}
	m.cell = arrow + magnitude + "\x0f"
	return m
}

type breadth struct{ up, down, flat, unknown int }

func (b breadth) String() string {
	var parts []string
	for _, v := range []struct {
		n     int
		label string
	}{{b.up, "up"}, {b.down, "down"}, {b.flat, "flat"}, {b.unknown, "unknown"}} {
		if v.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", v.n, v.label))
		}
	}
	return strings.Join(parts, " / ")
}

// Line returns at most one complete IRC body. Byte limits include native formatting.
func (b Bulletin) Line(baseline string, closes map[string]Close, limit int) string {
	var cells []string
	var counts breadth
	var best, worst *big.Rat
	var gain, loss string
	oldest, newest := "", ""
	for _, q := range b.Quotes {
		base := closes[q.Symbol]
		m := change(q, base)
		cell := m.cell
		if m.comparable {
			if oldest == "" || base.Date < oldest {
				oldest = base.Date
			}
			if base.Date > newest {
				newest = base.Date
			}
			if base.Date != baseline {
				cell += "@" + base.Date
			}
		}
		cells = append(cells, cell)
		switch {
		case !m.comparable:
			counts.unknown++
		case m.direction > 0:
			counts.up++
			if m.percent != nil && (best == nil || m.percent.Cmp(best) > 0) {
				best = m.percent
				gain = "top gain " + q.Symbol + " " + m.cell + "@" + base.Date
			}
		case m.direction < 0:
			counts.down++
			if m.percent != nil && (worst == nil || m.percent.Cmp(worst) < 0) {
				worst = m.percent
				loss = "top drop " + q.Symbol + " " + m.cell + "@" + base.Date
			}
		default:
			counts.flat++
		}
	}
	basis := "vs regular close " + baseline
	if baseline == "" {
		basis = "regular close unavailable"
	}
	totals := counts.String()
	ordered := credit + " · " + basis + " · ticker order | " + strings.Join(cells, " ")
	if len(ordered) <= limit {
		if full := ordered + " | " + totals; len(full) <= limit {
			return full
		}
		return ordered
	}
	// Report the whole list's breadth, with dated extrema when they fit.
	if oldest != "" && oldest != newest {
		basis = "vs regular closes " + oldest + "…" + newest
	} else if newest != "" {
		basis = "vs regular close " + newest
	}
	summary := credit + " · " + basis + " | " + totals
	if len(summary) > limit {
		// A long relay prefix can leave room only for dates and directional counts.
		summary = fmt.Sprintf("%s · %s | ▲%d ▼%d →%d ?%d", credit, basis, counts.up, counts.down, counts.flat, counts.unknown)
		if len(summary) > limit {
			return ""
		}
	}
	for _, leader := range []string{gain, loss} {
		if oldest == newest {
			leader = strings.TrimSuffix(leader, "@"+newest)
		}
		if leader != "" && len(summary)+len(" | ")+len(leader) <= limit {
			summary += " | " + leader
		}
	}
	return summary
}
