// Package numerics names IRC replies without assuming every network uses the same definition.
package numerics

import (
	_ "embed"
	"strings"
)

//go:embed catalog.tsv
var table string

type Definition struct {
	Code, Name string
	Aliases    []string
}

var catalog = func() map[string]Definition {
	m := make(map[string]Definition)
	for _, line := range strings.Split(strings.TrimSpace(table), "\n") {
		p := strings.Split(line, "\t")
		name := p[1]
		if name == "-" {
			if len(p) == 3 {
				name = p[2]
			} else {
				name = "Ambiguous numeric"
			}
		}
		m[p[0]] = Definition{p[0], name, p[2:]}
	}
	return m
}()

func Lookup(code string) (Definition, bool) {
	if len(code) != 3 {
		return Definition{}, false
	}
	for i := range code {
		if code[i] < '0' || code[i] > '9' {
			return Definition{}, false
		}
	}
	if d, ok := catalog[code]; ok {
		return d, true
	}
	return Definition{Code: code, Name: "Unassigned numeric"}, true
}

var meanings = map[string]string{"001": "Registration accepted", "002": "Server host information", "003": "Server creation time", "004": "Server version and modes", "005": "Network capabilities advertised", "324": "Channel modes received", "331": "Channel has no topic", "332": "Channel topic received", "333": "Topic metadata received", "352": "WHO entry received", "353": "Channel names received", "354": "Extended WHO entry received", "315": "WHO list complete", "366": "Channel names complete", "376": "End of message of the day", "422": "No message of the day", "433": "Nickname already in use", "437": "Resource temporarily unavailable", "403": "Channel does not exist", "405": "Channel limit reached", "471": "Channel is full", "473": "Channel requires an invitation", "474": "Banned from channel", "475": "Channel key required or incorrect", "477": "Channel requires identification", "481": "Insufficient privileges", "900": "Logged into services", "903": "SASL authentication succeeded", "904": "SASL authentication failed", "905": "SASL message too long", "906": "SASL authentication aborted", "907": "Already authenticated", "908": "SASL mechanisms advertised"}

func (d Definition) Summary() string {
	if s := meanings[d.Code]; s != "" {
		return s
	}
	return d.Name
}
