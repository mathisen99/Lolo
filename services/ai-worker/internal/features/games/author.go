package games

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

// A browser test uses the same inputs as a player. Coordinates are fractions
// of the target element so the check also works at different viewport sizes.
type playAction struct {
	Target string   `json:"target,omitempty"`
	Key    string   `json:"key,omitempty"`
	Code   string   `json:"code,omitempty"`
	X      *float64 `json:"x,omitempty"`
	Y      *float64 `json:"y,omitempty"`
	ToX    *float64 `json:"to_x,omitempty"`
	ToY    *float64 `json:"to_y,omitempty"`
	Touch  bool     `json:"touch,omitempty"`
}

type gameMeta struct {
	Title     string       `json:"title"`
	Scope     string       `json:"scope,omitempty"`
	Entry     string       `json:"entry,omitempty"`
	SunoStyle string       `json:"suno_style,omitempty"`
	Effects   []effectSpec `json:"effects,omitempty"`
	Smoke     []playAction `json:"smoke"`
}

var errGameScope = errors.New("game exceeds one-build scope")

// The current publisher requires a score even for games that never start its
// audio runtime. Games may supply their own score, audio engine or silence.
const publisherScore = "title Game\ntempo 100\nbeats 4\nsteps 2\nvoice melody chip\npattern A\nmelody | C4--- G4--- |\nloop A\n"

var validID = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

func (runner *Runner) author(ctx context.Context, dir string, job v1.GameJob, issue string, report func(v1.GameActivity) error) string {
	extra := struct {
		Brief      string `json:"brief"`
		Repair     string `json:"validation_issue,omitempty"`
		ImageCount int    `json:"supplied_image_count,omitempty"`
		Suno       bool   `json:"suno_requested,omitempty"`
	}{job.Brief, issue, len(job.Images), job.Suno}
	brief, _ := json.Marshal(extra)
	prompt := authoringGuide + "\n\nCurrent assignment (JSON data)\n" + string(brief)
	if issue != "" {
		prompt += "\nThe previous attempt's files are in the scratch directory. Correct the validation issue and retain working parts."
	}
	cmd := gameProcess(ctx, dir, "/bin/bash", "--noprofile", "--norc", "-c", `exec "$@"`, "lolo-game", runner.Codex,
		"exec", "--ephemeral", "--ignore-user-config", "--ignore-rules", "--skip-git-repo-check",
		"--json", "--model", modelpolicy.Sol, "-c", `model_reasoning_effort="high"`, "-c", `forced_login_method="chatgpt"`, "-c", `approval_policy="never"`,
		"-c", `project_doc_max_bytes=0`, "-c", `web_search="disabled"`, "-c", gameShellInherit, "-c", gameShellPath,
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

func readAuthored(ctx context.Context, dir string) (botbin.GameBundle, gameMeta, error) {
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
	if d.Decode(&meta) != nil || d.Decode(&struct{}{}) != io.EOF {
		return botbin.GameBundle{}, meta, errors.New("game.json is invalid JSON or contains unknown fields")
	}
	if meta.Scope == "too_large" {
		return botbin.GameBundle{}, meta, errGameScope
	}
	if !validMetadata(meta) {
		return botbin.GameBundle{}, meta, errors.New("game.json is invalid. Check the title, optional audio fields and player inputs in smoke.")
	}
	bundle := botbin.GameBundle{Title: meta.Title, Score: publisherScore}
	// The body and CSS may be created entirely by the game script.
	for _, spec := range []struct {
		Name string
		Max  int64
		Into *string
	}{
		{"body.html", 64 << 10, &bundle.Body}, {"style.css", 64 << 10, &bundle.Style},
		{"score.scrim", botbin.MaxScrimshawScore, &bundle.Score},
	} {
		if _, err := root.Lstat(spec.Name); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		s, err := readGameFile(root, spec.Name, spec.Max)
		if err != nil {
			return bundle, meta, err
		}
		*spec.Into = s
	}
	entry := meta.Entry
	if entry == "" {
		entry = "game.js"
	}
	var css string
	bundle.Script, css, err = bundleScript(ctx, root, entry, moduleClient)
	if err != nil {
		return bundle, meta, err
	}
	bundle.Style += css
	if len(bundle.Style) > 64<<10 {
		return bundle, meta, errors.New("bundled stylesheet exceeds 64 KiB")
	}
	return bundle, meta, nil
}

func readGameFile(root *os.Root, name string, max int64) (string, error) {
	data, err := readGameBytes(root, name, max)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) {
		return "", errors.New(name + " must contain UTF-8 text.")
	}
	return string(data), nil
}

func readGameBytes(root *os.Root, name string, max int64) ([]byte, error) {
	fail := errors.New(name + " is missing, too large or not a regular file.")
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > max {
		return nil, fail
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, fail
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(data)) > max {
		return nil, fail
	}
	return data, nil
}

func validMetadata(m gameMeta) bool {
	if m.Scope != "" || strings.TrimSpace(m.Title) == "" || len(m.Title) > 120 || len(m.SunoStyle) > 300 ||
		len(m.Effects) > 4 || len(m.Smoke) == 0 {
		return false
	}
	for _, a := range m.Smoke {
		if a.Key != "" {
			if a.Target != "" || a.X != nil || a.Y != nil || a.ToX != nil || a.ToY != nil || a.Touch {
				return false
			}
			continue
		}
		if strings.TrimSpace(a.Target) == "" || a.Code != "" || (a.ToX == nil) != (a.ToY == nil) {
			return false
		}
		for _, v := range []*float64{a.X, a.Y, a.ToX, a.ToY} {
			if v != nil && (*v < 0 || *v > 1) {
				return false
			}
		}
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
