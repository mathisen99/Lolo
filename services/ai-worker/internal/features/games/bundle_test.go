package games

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lolo.local/ai-worker/internal/features/botbin"
	v1 "lolo.local/contracts/v1"
)

func TestModularGameBundle(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for name, content := range map[string]string{
		"main.ts":   `import {play} from "./board.ts"; import "./theme.css"; play();`,
		"board.ts":  `import {label} from "npm:fixture@1.2.3"; export function play() { document.title = label; }`,
		"theme.css": "button { color: red }",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	client := &http.Client{Transport: gameRoundTrip(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.String() {
		case "https://esm.sh/fixture@1.2.3?target=es2022":
			body = `export * from "/fixture@1.2.3/es2022/fixture.mjs";`
		case "https://esm.sh/fixture@1.2.3/es2022/fixture.mjs":
			body = `export const label = "Paired tiles";`
		default:
			t.Fatalf("unexpected dependency %s", req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}
	js, css, err := bundleScript(t.Context(), root, "main.ts", client)
	if err != nil || !strings.Contains(js, "Paired tiles") || strings.Contains(js, "esm.sh") || !strings.Contains(css, "color:red") {
		t.Fatal(js, css, err)
	}
	for _, spec := range []string{"../../outside.js", "node:fs", "npm:fixture@latest", "https://example.com/code.js"} {
		if err := os.WriteFile(filepath.Join(dir, "main.ts"), []byte(`import "`+spec+`"`), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := bundleScript(t.Context(), root, "main.ts", client); err == nil {
			t.Fatal("accepted", spec)
		}
	}
}

func TestOversizeBriefStopsBeforePreview(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "game.json"), []byte(`{"scope":"too_large"}`), 0600); err != nil {
		t.Fatal(err)
	}
	r := new(Runner)
	result, err := r.validateAndPublish(t.Context(), dir, v1.GameJob{ID: "scope"}, func(string) error { t.Fatal("unexpected stage"); return nil })
	if err != nil || result.Stage != "failed" || result.Reason != v1.GameReasonScope {
		t.Fatal(result, err)
	}
}

func TestDOMGameInChrome(t *testing.T) {
	chrome := os.Getenv("LOLO_TEST_GAME_CHROME")
	if chrome == "" {
		t.Skip("requires a sandbox-capable local Chrome")
	}
	dir := t.TempDir()
	r := Runner{Node: "/usr/bin/node", Chrome: chrome}
	test := func(js string) error {
		preview := botbin.GamePreview{HTML: "<button id='tile'>Face down</button><script>" + js + "</script>", Policy: "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline'"}
		return r.smoke(context.Background(), dir, preview, gameMeta{Smoke: []playAction{{Target: "#tile", Touch: true}}}, 0, false, false, 0)
	}
	js := `const tile = document.querySelector('button');window.LoloGameCheck=()=>tile.textContent==='Ace';`
	if err := test(js + `tile.onclick=()=>tile.textContent='Ace';`); err != nil {
		t.Fatal(err)
	}
	var invalid botbin.InvalidGame
	if err := test(js); !errors.As(err, &invalid) {
		t.Fatalf("broken interaction accepted or browser unavailable: %v", err)
	}
}
