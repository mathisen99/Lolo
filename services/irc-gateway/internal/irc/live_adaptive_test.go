package irc

import (
	"lolo.local/contracts/toolspec"
	"slices"
	"strings"
	"testing"
)

func TestLiveAdaptiveAndNotes(t *testing.T) {
	withLiveAgent(t, func(s *session, ask liveMention) {
		reply, _ := ask("Tester", "#fixture", "Lolo, what colour do red and blue paint usually make? One word is enough.")
		if !strings.Contains(reply, "purple") && !strings.Contains(reply, "violet") {
			t.Fatal(reply)
		}
		reply, _ = ask("Tester", "#fixture", "Lolo, explain how to go from Helsinki to Turku. Actually, change that: forget travel. For an IRC beginner explain JOIN and PART, give an example of each for #garden, and tell me what happens to my nick when I leave.")
		for _, term := range []string{"join", "part", "#garden", "nick"} {
			if !strings.Contains(reply, term) {
				t.Fatal(reply)
			}
		}
		if n := strings.Count(reply, "privmsg #fixture"); n < 1 || n > 3 {
			t.Fatal(reply)
		}
		reply, calls := ask("Tester", "#fixture", "Lolo, save a personal bookmark for me here: book club notes at https://example.org/bookclub")
		if !slices.Contains(calls, toolspec.Notes.Name) {
			t.Fatal(reply, calls)
		}
		reply, calls = ask("Tester", "#fixture", "Lolo, find my book club bookmark and give me its URL.")
		if !slices.Contains(calls, toolspec.Notes.Name) || !strings.Contains(reply, "https://example.org/bookclub") {
			t.Fatal(reply, calls)
		}
		reply, _ = ask("Tester", "#fixture", "Lolo, show me how to reverse a list in Python, with a small example in a paste if publishing is available. I still need the working expression here if it isn't.")
		if !strings.Contains(reply, "[::-1]") && !strings.Contains(reply, "reverse") {
			t.Fatal(reply)
		}
	})
}
