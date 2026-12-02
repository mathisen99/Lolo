package addressing

import "testing"

func TestMention(t *testing.T) {
	for text, want := range map[string]bool{"Lolo: hi": true, "hey lOlO, how?": true, "@Lolo hi": true, "Lolol and xLolo": false, "Lolo_": false, "https://host/Lolo": false, "\x60Lolo\x60": false, "\x60\x60\x60Lolo\x60\x60\x60": false, "url https://lolo.net then Lolo": true, "MäLolo": false} {
		if Mention(text, "Lolo", "rfc1459") != want {
			t.Errorf("%q", text)
		}
	}
	if !Mention("hey [bot]_", "{Bot}_", "rfc1459") {
		t.Fatal("case mapping or fallback nick")
	}
}
