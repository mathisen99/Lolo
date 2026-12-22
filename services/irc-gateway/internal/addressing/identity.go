package addressing

import (
	"strings"

	"github.com/lrstanley/girc"
)

func Fold(s, mapping string) string {
	b := []byte(s)
	for i, c := range b {
		switch {
		case c >= 'A' && c <= 'Z':
			b[i] = c + 32
		case mapping != "ascii" && (c == '[' || c == ']' || c == '\\'):
			b[i] = c + 32
		case mapping == "rfc1459" && c == '^':
			b[i] = '~'
		}
	}
	return string(b)
}
func Mask(s, mapping string) (string, bool) {
	nick, rest, ok := strings.Cut(s, "!")
	if !ok || !girc.IsValidNick(nick) || strings.Contains(nick, "?") {
		return "", false
	}
	ident, host, ok := strings.Cut(rest, "@")
	if !ok || ident == "" || host == "" || len(rest) > 350 {
		return "", false
	}
	for _, r := range ident + host {
		if r <= 32 || r >= 127 || strings.ContainsRune("!*?@,", r) {
			return "", false
		}
	}
	return Fold(nick, mapping) + "!" + ident + "@" + strings.ToLower(host), true
}
func Channel(s string) bool {
	return len(s) > 1 && len(s) <= 50 && (s[0] == '#' || s[0] == '&') && girc.IsValidChannel(s) && !strings.ContainsAny(s, ":,\x00\r\n \t")
}

// Host extracts the server-supplied host from a canonical mask for rate limits.
func Host(mask string) string {
	_, host, _ := strings.Cut(mask, "@")
	return host
}
