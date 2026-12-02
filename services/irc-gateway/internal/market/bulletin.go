// Package market reads stylometer's delimited quote bulletins and renders IRC recaps.
package market

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/lrstanley/girc"
)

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

// A missing percentage can still have a direction when the close was zero or negative.
type movement struct {
	cell       string
	direction  int
	comparable bool
}

func change(q, base Quote) movement {
	if base.value == nil {
		return movement{cell: "\x0314?close\x0f"}
	}
	if q.Unit != base.Unit {
		return movement{cell: "\x0314?unit\x0f"}
	}
	delta := new(big.Rat).Sub(q.value, base.value)
	m := movement{direction: delta.Sign(), comparable: true}
	arrow := "\x0314→"
	switch m.direction {
	case 1:
		arrow = "\x0303▲"
	case -1:
		arrow = "\x0304▼"
	}
	magnitude := "n/a"
	if base.value.Sign() > 0 {
		percent := new(big.Rat).Quo(delta, base.value)
		percent.Mul(percent, big.NewRat(100, 1))
		rounded := new(big.Rat).Abs(percent).FloatString(2)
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
func (b Bulletin) Line(closes map[string]Quote, limit int) string {
	var cells []string
	var counts breadth
	for _, q := range b.Quotes {
		m := change(q, closes[q.Symbol])
		cells = append(cells, q.Symbol+" "+m.cell)
		switch {
		case !m.comparable:
			counts.unknown++
		case m.direction > 0:
			counts.up++
		case m.direction < 0:
			counts.down++
		default:
			counts.flat++
		}
	}
	totals := "| " + counts.String()
	full := "| " + strings.Join(cells, " ") + " " + totals
	if len(full) <= limit {
		return full
	}
	if plain := girc.StripRaw(full); len(plain) <= limit {
		return plain
	}
	if len(totals) <= limit {
		return totals
	}
	return ""
}
