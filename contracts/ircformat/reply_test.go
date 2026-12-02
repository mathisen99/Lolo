package ircformat

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestOverflowKeepsVisibleSource(t *testing.T) {
	const link = "https://example.org/report"
	const other = "https://example.org/background"
	summary := "Key finding. " + strings.Repeat("Another detail. ", 40)
	for _, tc := range []struct {
		text    string
		visible bool
	}{{summary + link, true}, {summary, false}} {
		lines := Overflow("Mira", tc.text, "", 60, other, link)
		wire := strings.Join(lines, " ")
		if len(lines) > 3 || !strings.Contains(wire, "Key finding.") || strings.Contains(wire, link) != tc.visible || strings.Contains(wire, other) {
			t.Fatal(lines)
		}
	}
}

func TestLines(t *testing.T) {
	for n := 1; n <= 4; n++ {
		out := Lines("Mira", strings.TrimSpace(strings.Repeat("åäö one\n", n)), 60)
		if n <= 3 && (len(out) != n || !strings.HasPrefix(out[0], "Mira: ")) {
			t.Fatal(out)
		}
		if n > 3 && out != nil {
			t.Fatal(out)
		}
	}
	out := Lines("Mira", "**yes** [green]great news[/green] and *fine*.", 105)
	if len(out) != 1 || !strings.Contains(out[0], "\x0303great news\x0f") || !strings.Contains(out[0], "\x02yes\x0f") || !strings.Contains(out[0], "\x1dfine\x0f") {
		t.Fatal(out)
	}
	for _, s := range []string{"\x60\x60\x60go\nx\n\x60\x60\x60", "h | j\n---|---\nx|y", "https://example.net/" + strings.Repeat("a", 110)} {
		if Lines("N", s, 60) != nil {
			t.Fatal(s)
		}
	}
	text := strings.Repeat("åäö ", 14)
	for _, line := range Lines("N", text, 30) {
		if len(line) > 30 || !utf8.ValidString(line) {
			t.Fatal(line)
		}
	}
	if s := Clean("\x0304BAD\x0f\r\x01"); s != "BAD" {
		t.Fatal(s)
	}
	if o := Overflow("Mira", strings.Repeat("context ", 50), "https://botbin.net/p/abc", 80); len(o) == 0 || len(o) > 2 || !strings.HasSuffix(o[len(o)-1], "https://botbin.net/p/abc") {
		t.Fatal(o)
	}
}
