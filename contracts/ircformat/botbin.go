package ircformat

import (
	"regexp"
	"strings"
)

var barePaste = regexp.MustCompile(`(^|[\s(<\["'\x60*“‘])botbin\.net/paste/`)

// ExpandPasteLinks restores HTTPS only for standalone paste displays in a
// draft. The gateway still checks the exact URL against request evidence.
func ExpandPasteLinks(text string) string {
	return barePaste.ReplaceAllString(text, "${1}https://botbin.net/paste/")
}

// LinkToken separates a URL from trailing prose and Markdown emphasis.
func LinkToken(token string) string {
	return strings.TrimRight(token, ".,!?;:\"'”’*")
}
