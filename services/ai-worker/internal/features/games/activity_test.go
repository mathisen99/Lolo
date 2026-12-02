package games

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	v1 "lolo.local/contracts/v1"
)

func TestAuthorOutputStreamsSelectedCodexActivity(t *testing.T) {
	var got []v1.GameActivity
	out := authorOutput{report: func(event v1.GameActivity) error {
		got = append(got, event)
		return nil
	}}
	write := func(chunk string) {
		t.Helper()
		if _, err := fmt.Fprint(&out, chunk); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"type":"item.completed","item":{"type":"agent_mess`)
	write(`age","text":"Built the board.\nChecking controls."}}` + "\n")
	if len(got) != 1 || out.completed {
		t.Fatalf("commentary did not arrive before turn completed: %v", got)
	}
	write(`{"type":"item.completed","item":{"type":"reasoning","text":"private reasoning"}}` + "\n")
	write(`{"type":"item.completed","item":{"type":"file_change","changes":[{"path":"/tmp/job/game.js"},{"path":"/tmp/job/private"}]}}` + "\n")
	write(`{"type":"item.completed","item":{"type":"command_execution","exit_code":2,"command":"private command","aggregated_output":"private output"}}` + "\n")
	write(strings.Repeat("x", 65<<10))
	write("\n" + `{"type": "turn.completed"}` + "\n")
	want := []v1.GameActivity{
		{Kind: "message", Text: "Built the board. Checking controls."},
		{Kind: "files_changed", Text: "game.js"},
		{Kind: "command_failed", Text: "Exit status 2"},
		{Kind: "finished"},
	}
	if !reflect.DeepEqual(got, want) || !out.completed {
		t.Fatalf("got %v, completed %v", got, out.completed)
	}
	if text := activityText(strings.Repeat("🎮", 512)); len(text) > v1.MaxGameActivityText || !utf8.ValidString(text) {
		t.Fatal("activity was not clipped at a UTF-8 boundary")
	}
}
