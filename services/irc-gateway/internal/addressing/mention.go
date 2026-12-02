package addressing

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var quoted = regexp.MustCompile("(?i)(?:[a-z][a-z0-9+.-]*://|www\\.)\\S+|\x60+[^\x60]*(?:\x60+|$)")

func nickRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("-[]\\^_\x60{}|~", r)
}

// Body removes an IRC address prefix. Mentions elsewhere in the message keep
// their original meaning, including mentions inside a question about the bot.
func Body(text, nick, mapping string) string {
	s := strings.TrimSpace(text)
	i := strings.IndexFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r == ':' || r == ',' })
	if i <= 0 || Fold(s[:i], mapping) != Fold(nick, mapping) {
		return text
	}
	body := strings.TrimSpace(strings.TrimLeft(s[i:], ":,"))
	if body == "" {
		return text
	}
	return body
}

// NickWords returns case-folded IRC tokens outside URLs and inline code.
func NickWords(text, mapping string) []string {
	folded := Fold(quoted.ReplaceAllString(text, " "), mapping)
	return strings.FieldsFunc(folded, func(r rune) bool { return !nickRune(r) })
}

func Mention(text, nick, mapping string) bool {
	return slices.Contains(NickWords(text, mapping), Fold(nick, mapping))
}
