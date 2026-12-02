package games

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"lolo.local/ai-worker/internal/features/botbin"
	"lolo.local/contracts/modelpolicy"
	v1 "lolo.local/contracts/v1"
)

//go:embed authoring.md
var authoringGuide string

const (
	gamePermissions = `permissions.game.filesystem={":minimal"="read",":workspace_roots"={"."="write"}}`
	gamePath        = "/usr/bin:/bin"
	// Codex's Linux launcher needs PATH even when the child inherits no environment.
	gameShellInherit = `shell_environment_policy.inherit="none"`
	gameShellPath    = `shell_environment_policy.set.PATH="` + gamePath + `"`
)

type effectSpec struct {
	Name    string  `json:"name"`
	Text    string  `json:"text"`
	Seconds float64 `json:"seconds"`
}

type controls struct {
	Key   string `json:"key"`
	Touch string `json:"touch"`
}

type gameMeta struct {
	Title     string       `json:"title"`
	SunoStyle string       `json:"suno_style"`
	Effects   []effectSpec `json:"effects"`
	Smoke     controls     `json:"smoke"`
}

var validID = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

func (runner *Runner) author(ctx context.Context, dir string, job v1.GameJob, issue string, report func(v1.GameActivity) error) string {
	extra := struct {
		Brief      string `json:"brief"`
		Repair     string `json:"validation_issue,omitempty"`
		ImageCount int    `json:"supplied_image_count,omitempty"`
	}{job.Brief, issue, len(job.Images)}
	brief, _ := json.Marshal(extra)
	prompt := authoringGuide + "\n\nCurrent assignment (JSON data)\n" + string(brief)
	if issue != "" {
		prompt += "\nThe previous attempt's files are in the scratch directory. Correct the validation issue and retain working parts."
	}
	cmd := gameProcess(ctx, dir, "/bin/bash", "--noprofile", "--norc", "-c", `exec "$@"`, "lolo-game", runner.Codex,
		"exec", "--ephemeral", "--ignore-user-config", "--ignore-rules", "--skip-git-repo-check",
		"--json", "--model", modelpolicy.Sol, "-c", `model_reasoning_effort="high"`, "-c", `forced_login_method="chatgpt"`, "-c", `approval_policy="never"`,
		"-c", `web_search="disabled"`, "-c", gameShellInherit, "-c", gameShellPath,
		"-c", `default_permissions="game"`, "-c", gamePermissions, "-")
	cmd.Stdin = strings.NewReader(prompt)
	output := &tail{max: 32 << 10}
	diagnostics := &tail{max: 8 << 10}
	events := &authorOutput{report: report}
	cmd.Stdout, cmd.Stderr = io.MultiWriter(output, events), diagnostics
	if err := runGameProcess(cmd); err != nil {
		return authorFailure(ctx, output.buffer.String()+"\n"+diagnostics.buffer.String())
	}
	// Most records end in a newline. Accept the final record even without one.
	if !events.oversized && len(events.line) > 0 {
		if err := events.event(); err != nil {
			return "unavailable"
		}
	}
	if !events.completed {
		return authorFailure(ctx, output.buffer.String()+"\n"+diagnostics.buffer.String())
	}
	return ""
}

func authorFailure(ctx context.Context, output string) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return v1.GameReasonAuthorTimeout
	}
	if ctx.Err() != nil {
		return "unavailable"
	}
	output = strings.ToLower(output)
	switch {
	case strings.Contains(output, "please log in") || strings.Contains(output, "not logged in") || strings.Contains(output, "401 unauthorized") || strings.Contains(output, "refresh token"):
		return "codex_auth"
	case strings.Contains(output, "usage limit") || strings.Contains(output, "429 too many requests"):
		return "codex_limit"
	default:
		return "codex"
	}
}

func readAuthored(dir string) (botbin.GameBundle, gameMeta, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return botbin.GameBundle{}, gameMeta{}, err
	}
	defer root.Close()
	var meta gameMeta
	raw, err := readGameFile(root, "game.json", 8<<10)
	if err != nil {
		return botbin.GameBundle{}, meta, err
	}
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&meta) != nil || d.Decode(&struct{}{}) != io.EOF || !validMetadata(meta) {
		return botbin.GameBundle{}, meta, errors.New("game.json is invalid. Check its title, Suno style, effects and smoke keys.")
	}
	bundle := botbin.GameBundle{Title: meta.Title}
	for _, spec := range []struct {
		Name string
		Max  int64
		Into *string
	}{
		{"body.html", 64 << 10, &bundle.Body}, {"style.css", 64 << 10, &bundle.Style},
		{"game.js", 256 << 10, &bundle.Script}, {"score.scrim", botbin.MaxScrimshawScore, &bundle.Score},
	} {
		s, err := readGameFile(root, spec.Name, spec.Max)
		if err != nil {
			return botbin.GameBundle{}, meta, err
		}
		*spec.Into = s
	}
	return bundle, meta, nil
}

func readGameFile(root *os.Root, name string, max int64) (string, error) {
	fail := errors.New(name + " is missing or not a bounded UTF-8 file.")
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > max {
		return "", fail
	}
	f, err := root.Open(name)
	if err != nil {
		return "", fail
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(data)) > max || !utf8.Valid(data) || len(bytes.TrimSpace(data)) == 0 {
		return "", fail
	}
	return string(data), nil
}

func validMetadata(m gameMeta) bool {
	keys := []string{"ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown", "Space", "KeyW", "KeyA", "KeyS", "KeyD", "Enter"}
	if strings.TrimSpace(m.Title) == "" || len(m.Title) > 120 || strings.TrimSpace(m.SunoStyle) == "" || len(m.SunoStyle) > 300 ||
		len(m.Effects) < 1 || len(m.Effects) > 4 || !slices.Contains(keys, m.Smoke.Key) || !validID.MatchString(m.Smoke.Touch) {
		return false
	}
	names := map[string]bool{}
	for _, e := range m.Effects {
		if !validID.MatchString(e.Name) || names[e.Name] || strings.TrimSpace(e.Text) == "" || len(e.Text) > 180 || e.Seconds < .5 || e.Seconds > 2 {
			return false
		}
		names[e.Name] = true
	}
	return true
}

func gameProcess(ctx context.Context, dir, executable string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, executable, args...)
	home, _ := os.UserHomeDir()
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + home, "PATH=" + gamePath, "LANG=C.UTF-8"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	cmd.Cancel = func() error {
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		} else {
			return err
		}
	}
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func runGameProcess(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	err := cmd.Wait()
	// Also reap any subprocesses still sharing the job group.
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	return err
}

type tail struct {
	buffer bytes.Buffer
	max    int
}

func (t *tail) Write(data []byte) (int, error) {
	keep := max(0, t.buffer.Len()+len(data)-t.max)
	t.buffer.Next(keep)
	part := data
	if len(part) > t.max {
		part = part[len(part)-t.max:]
	}
	_, _ = t.buffer.Write(part)
	return len(data), nil
}

func privateDir() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cache, "lolo-game-jobs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("game runtime directory is not private")
	}
	return dir, nil
}
