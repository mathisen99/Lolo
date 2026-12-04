package games

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"lolo.local/ai-worker/internal/features/botbin"
)

//go:embed smoke.mjs
var smokeScript []byte

var errBrowserUnavailable = errors.New("browser checks unavailable")

type smokeInput struct {
	HTML       string       `json:"html"`
	Policy     string       `json:"policy"`
	Smoke      []playAction `json:"smoke"`
	Images     int          `json:"images"`
	Effects    int          `json:"effects"`
	Music      bool         `json:"music"`
	Soundtrack bool         `json:"soundtrack"`
}

func (runner *Runner) smoke(ctx context.Context, dir string, preview botbin.GamePreview, meta gameMeta, effects int, soundtrack, music bool, images int) error {
	ctx, cancel := context.WithTimeout(ctx, 32*time.Second)
	defer cancel()
	testDir, err := os.MkdirTemp(dir, "browser-")
	if err != nil {
		return errors.Join(errBrowserUnavailable, err)
	}
	defer os.RemoveAll(testDir)
	input, err := json.Marshal(smokeInput{HTML: preview.HTML, Policy: preview.Policy, Smoke: meta.Smoke, Images: images, Effects: effects, Soundtrack: soundtrack, Music: music})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(testDir, "smoke.mjs"), smokeScript, 0600); err != nil {
		return errors.Join(errBrowserUnavailable, err)
	}
	cmd := gameProcess(ctx, testDir, runner.Node, filepath.Join(testDir, "smoke.mjs"), runner.Chrome)
	cmd.Stdin = strings.NewReader(string(input))
	output := &tail{max: 4096}
	cmd.Stdout, cmd.Stderr = output, output
	if err := runGameProcess(cmd); err != nil {
		if ctx.Err() != nil {
			if strings.Contains(output.buffer.String(), "Checking game preview") {
				return botbin.InvalidGame("Browser smoke test timed out.")
			}
			return errBrowserUnavailable
		}
		if _, issue, found := strings.Cut(output.buffer.String(), "FAIL: "); found {
			if message, _, _ := strings.Cut(issue, "\n"); message != "" && len(message) < 360 {
				return botbin.InvalidGame(message)
			}
		}
		return errBrowserUnavailable
	}
	return nil
}
