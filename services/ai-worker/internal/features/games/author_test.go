package games

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	v1 "lolo.local/contracts/v1"
)

func TestAuthorOutputStaysInWorkspace(t *testing.T) {
	dir := t.TempDir()
	other := filepath.Join(t.TempDir(), "private")
	if err := os.WriteFile(other, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(dir, "game.json")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readAuthored(dir); err == nil || !strings.Contains(err.Error(), "game.json") {
		t.Fatal("accepted a symlink outside of the work directory")
	}
}

func TestAuthorDeadlineReportsAuthoringTimeout(t *testing.T) {
	ctx, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()
	if got := authorFailure(ctx, ""); got != v1.GameReasonAuthorTimeout {
		t.Fatal(got)
	}
}

func TestGameSandboxCanCheckJavaScript(t *testing.T) {
	codex := os.Getenv("LOLO_TEST_GAME_SANDBOX_CODEX")
	if codex == "" {
		t.Skip("set LOLO_TEST_GAME_SANDBOX_CODEX to exercise the installed offline Codex sandbox")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "game.js"), []byte("const score = 0;\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 15*time.Second)
	defer stop()
	cmd := gameProcess(ctx, dir, codex, "sandbox", "-P", "game",
		"-c", gamePermissions, "-c", gameShellInherit, "-c", gameShellPath, "--", "node", "--check", "game.js")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("game sandbox could not check JavaScript: %v\n%s", err, out)
	}
}

func TestLiveCodexGameAuthor(t *testing.T) {
	codex := os.Getenv("LOLO_TEST_GAME_CODEX")
	if codex == "" {
		t.Skip("uses a signed-in Codex CLI")
	}
	ctx, stop := context.WithTimeout(context.Background(), 8*time.Minute)
	defer stop()
	workspace := os.Getenv("LOLO_TEST_GAME_WORKSPACE")
	if workspace == "" {
		workspace = t.TempDir()
	}
	r := Runner{Codex: codex}
	job := v1.GameJob{
		Brief: "Build a compact polished game named Signal Orchard about guiding a small maintenance cart along three orchard lanes to catch fallen signal fruit. Use a dark illustrated canopy, golden fruit, on-screen movement controls, and a short original chiptune loop. Make each arrow/touch movement count as a move.",
	}
	reported := 0
	if status := r.author(ctx, workspace, job, "", func(event v1.GameActivity) error {
		t.Logf("%s %s", event.Kind, event.Text)
		reported++
		return nil
	}); status != "" {
		t.Fatal(status)
	}
	if reported < 3 {
		t.Fatalf("expected live Codex activity, got %d events", reported)
	}
	_, meta, err := readAuthored(workspace)
	if err != nil || len(meta.Effects) == 0 {
		t.Fatal("invalid Codex output", err)
	}
	t.Log("Codex completed a Phaser game with an original soundtrack score")
}
