package ircformat

import (
	"strings"
	"testing"
)

func TestStyleSpansWrapAcrossMessages(t *testing.T) {
	lines := Lines("M", "**one two three four five six**.", 18)
	if len(lines) < 2 {
		t.Fatal(lines)
	}
	for _, line := range lines {
		if len(line) > 18 || strings.Count(line, "\x02") != 1 || strings.Count(line, "\x0f") != 1 {
			t.Fatalf("broken emphasis in %q", lines)
		}
	}
	if !strings.Contains(lines[0], "one two") {
		t.Fatal(lines)
	}
}
