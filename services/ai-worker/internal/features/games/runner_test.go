package games

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lolo.local/ai-worker/internal/features/botbin"
	v1 "lolo.local/contracts/v1"
)

type gameRoundTrip func(*http.Request) (*http.Response, error)

func (f gameRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestRunnerRepairsEachFailedCheckBeforePublishing(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	codex := filepath.Join(t.TempDir(), "codex")
	// Each turn requires both the previous files and the new validation feedback.
	const turns = `#!/bin/sh
set -eu
prompt=$(cat)
if [ ! -e game.json ]; then
	echo '{}' > game.json
elif [ ! -e body.html ]; then
	echo "$prompt" | grep -q 'game.json is invalid'
	echo '{"title":"Arcade","suno_style":"chiptune","effects":[{"name":"pop","text":"bubble","seconds":1}],"smoke":[{"key":" "}]}' > game.json
	echo '<select></select>' > body.html
	echo css > style.css
	echo js > game.js
	echo music > score.scrim
elif grep -q select body.html; then
	echo "$prompt" | grep -q 'Unsupported game markup element: select'
	echo '<button>Play</button>' > body.html
else
	echo "$prompt" | grep -q 'Restart did not reset the round'
	echo 'document.title = "fixed"' > game.js
fi
echo '{"type":"turn.completed"}'
`
	if err := os.WriteFile(codex, []byte(turns), 0700); err != nil {
		t.Fatal(err)
	}
	node := filepath.Join(t.TempDir(), "smoke")
	if err := os.WriteFile(node, []byte(`#!/bin/sh
cat >/dev/null
if ! grep -q fixed ../game.js; then
	echo 'FAIL: Restart did not reset the round.'
	exit 1
fi
`), 0700); err != nil {
		t.Fatal(err)
	}
	const id = "ABCDEFGHIJKLMNOPQRST"
	published := 0
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	http.DefaultTransport = gameRoundTrip(func(r *http.Request) (*http.Response, error) {
		payload, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		resp := &http.Response{StatusCode: 200, Header: make(http.Header)}
		var body string
		switch r.URL.Path {
		case "/api/lolo/games/preview":
			if strings.Contains(string(payload), "select") {
				resp.StatusCode = 422
				body = `{"message":"Unsupported game markup element: select"}`
			} else {
				resp.Header.Set("Content-Security-Policy", "sandbox allow-scripts;")
				body = "preview"
			}
		case "/api/lolo/games":
			if !strings.Contains(string(payload), "fixed") {
				t.Fatal("published before browser repair")
			}
			published++
			body = fmt.Sprintf(`{"job_id":%q,"viewer_url":"https://botbin.net/site/aa1234567890","expires_at":%q}`, id, time.Now().Add(time.Hour).Format(time.RFC3339))
		default:
			t.Fatalf("unexpected request %s", r.URL.Path)
		}
		resp.Body = io.NopCloser(strings.NewReader(body))
		return resp, nil
	})
	r := Runner{Codex: codex, Node: node, Chrome: "/bin/false", Publisher: botbin.NewPages("token", strings.Repeat("x", 64)).Games()}
	var repairs int
	// A regression should terminate the test even if it keeps resubmitting broken files.
	ctx, stop := context.WithTimeout(t.Context(), 15*time.Second)
	defer stop()
	final := r.Run(ctx, v1.GameJob{ID: id, Brief: "Arcade", IncludeActivity: true}, func(u v1.GameUpdate) error {
		if u.Activity != nil && u.Activity.Kind == "repair" {
			repairs++
		}
		return nil
	})
	if !final.Published() || published != 1 || repairs != 3 {
		t.Fatalf("final=%+v publications=%d repairs=%d", final, published, repairs)
	}
}
