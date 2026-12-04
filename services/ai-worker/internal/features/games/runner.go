// Package games runs the owner-only Codex game build, validation and publishing pipeline.
package games

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"lolo.local/ai-worker/internal/features/botbin"
	"lolo.local/ai-worker/internal/features/elevenlabs"
	"lolo.local/ai-worker/internal/features/suno"
	v1 "lolo.local/contracts/v1"
)

type Runner struct {
	Codex, Chrome, Node string
	Publisher           *botbin.GameClient
	Effects             *elevenlabs.Client
}

func (r *Runner) Ready() bool {
	return r != nil && r.Publisher != nil && filepath.IsAbs(r.Codex) && filepath.IsAbs(r.Chrome) && filepath.IsAbs(r.Node)
}

func (r *Runner) Run(ctx context.Context, job v1.GameJob, report func(v1.GameUpdate) error) v1.GameUpdate {
	fail := func(reason string) v1.GameUpdate {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			reason = v1.GameReasonBuildTimeout
		}
		return v1.GameUpdate{ID: job.ID, Stage: "failed", Reason: reason}
	}
	phase := func(stage string) error { return report(v1.GameUpdate{ID: job.ID, Stage: stage}) }
	if !r.Ready() {
		return v1.GameUpdate{ID: job.ID, Stage: "unavailable"}
	}
	root, err := privateDir()
	if err != nil {
		return fail("unavailable")
	}
	lock, err := os.OpenFile(filepath.Join(root, "build.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return fail("unavailable")
	}
	defer lock.Close()
	switch err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); {
	case errors.Is(err, syscall.EWOULDBLOCK):
		return v1.GameUpdate{ID: job.ID, Stage: "busy"}
	case err != nil:
		return fail("unavailable")
	}
	dir, err := os.MkdirTemp(root, job.ID+"-")
	if err != nil {
		return fail("unavailable")
	}
	defer os.RemoveAll(dir)
	for i, b := range job.Images {
		ext := strings.TrimPrefix(http.DetectContentType(b), "image/")
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("image%d.%s", i+1, ext)), b, 0400); err != nil {
			return fail("unavailable")
		}
	}
	var issue string
	var activity func(v1.GameActivity) error
	if job.IncludeActivity {
		count := 0
		activity = func(event v1.GameActivity) error {
			if count == v1.MaxGameActivities {
				return nil
			}
			count++
			if count == v1.MaxGameActivities {
				event = v1.GameActivity{Kind: "limit"}
			}
			return report(v1.GameUpdate{ID: job.ID, Activity: &event})
		}
	}
	for {
		if ctx.Err() != nil || phase("building") != nil {
			return fail("unavailable")
		}
		if issue != "" && activity != nil {
			if err := activity(v1.GameActivity{Kind: "repair"}); err != nil {
				return fail("unavailable")
			}
		}
		if reason := r.author(ctx, dir, job, issue, activity); reason != "" {
			return fail(reason)
		}
		result, err := r.validateAndPublish(ctx, dir, job, phase)
		if err == nil {
			return result
		}
		var invalid botbin.InvalidGame
		if !errors.As(err, &invalid) {
			if errors.Is(err, errBrowserUnavailable) {
				return fail("unavailable")
			}
			return fail("botbin")
		}
		issue = invalid.Error()
		slog.Info("Returning game validation issue to Codex", "job", job.ID, "check", issue)
	}
}

// A definite source rejection goes back to the author. A lost publication
// response leaves the gateway to reconcile the receipt under the same job ID.
func (r *Runner) validateAndPublish(ctx context.Context, dir string, job v1.GameJob, phase func(string) error) (v1.GameUpdate, error) {
	var result v1.GameUpdate
	bundle, meta, err := readAuthored(ctx, dir)
	if errors.Is(err, errModuleUnavailable) {
		return v1.GameUpdate{ID: job.ID, Stage: "unavailable"}, nil
	}
	if errors.Is(err, errGameScope) {
		return v1.GameUpdate{ID: job.ID, Stage: "failed", Reason: v1.GameReasonScope}, nil
	}
	if err != nil {
		return result, botbin.InvalidGame(err.Error())
	}
	unavailable := v1.GameUpdate{ID: job.ID, Stage: "unavailable"}
	if phase("testing") != nil {
		return unavailable, nil
	}
	bundle.Images = job.Images
	if err := r.testBundle(ctx, dir, bundle, meta, job.Suno); err != nil {
		return result, err
	}
	if (job.Suno || len(meta.Effects) > 0) && phase("audio") != nil {
		return unavailable, nil
	}
	bundle.Effects = make(map[string][]byte)
	for _, effect := range meta.Effects {
		if ctx.Err() != nil {
			return unavailable, nil
		}
		audio, credits, err := r.Effects.Effect(ctx, effect.Text, effect.Seconds)
		if err == nil {
			bundle.Effects[effect.Name] = audio
			slog.Info("Game effect generated", "job", job.ID, "effect", effect.Name, "credits", credits)
		} else {
			slog.Info("Game effect fell back to synthesis", "job", job.ID, "effect", effect.Name, "error", err)
		}
	}
	if job.Suno && ctx.Err() == nil {
		if strings.TrimSpace(meta.SunoStyle) == "" {
			meta.SunoStyle = "Instrumental soundtrack for " + meta.Title
		}
		bundle.Soundtrack = gameSoundtrack(ctx, job.ID, meta)
	}
	if len(bundle.Effects) != 0 || len(bundle.Soundtrack) != 0 {
		if phase("testing") != nil {
			return unavailable, nil
		}
		// Check playback of the final bundled audio, keeping independently working assets.
		if err := r.testBundle(ctx, dir, bundle, meta, job.Suno); err != nil {
			slog.Info("Game audio validation fell back", "job", job.ID, "check", err)
			if len(bundle.Soundtrack) != 0 {
				bundle.Soundtrack = nil
				if len(bundle.Effects) != 0 {
					err = r.testBundle(ctx, dir, bundle, meta, job.Suno)
				}
			}
			if err != nil {
				bundle.Effects = nil
				if err := r.testBundle(ctx, dir, bundle, meta, job.Suno); err != nil {
					return result, err
				}
			}
		}
	}
	reason := ""
	switch {
	case job.Suno && len(bundle.Soundtrack) == 0 && len(bundle.Effects) < len(meta.Effects):
		reason = "local_audio"
	case job.Suno && len(bundle.Soundtrack) == 0:
		reason = "scrimshaw"
	case len(bundle.Effects) < len(meta.Effects):
		reason = "local_effects"
	}
	if phase("publishing") != nil {
		return unavailable, nil
	}
	receipt, err := r.Publisher.Publish(ctx, job.ID, bundle)
	if err != nil {
		return result, err
	}
	return published(job.ID, receipt, reason), nil
}

func (r *Runner) testBundle(ctx context.Context, dir string, bundle botbin.GameBundle, meta gameMeta, music bool) error {
	preview, err := r.Publisher.Preview(ctx, bundle)
	if err != nil {
		return err
	}
	return r.smoke(ctx, dir, preview, meta, len(bundle.Effects), len(bundle.Soundtrack) > 0, music || bundle.Score != publisherScore, len(bundle.Images))
}

func (r *Runner) Receipt(ctx context.Context, id string) (v1.GameUpdate, error) {
	out, err := r.Publisher.Receipt(ctx, id)
	if err != nil || out.URL == "" {
		return v1.GameUpdate{ID: id, Stage: "missing"}, err
	}
	return published(id, out, ""), nil
}

func published(id string, result botbin.GameReceipt, reason string) v1.GameUpdate {
	return v1.GameUpdate{ID: id, Stage: "done", URL: result.URL, ExpiresAt: result.ExpiresAt, Reason: reason}
}

func gameSoundtrack(ctx context.Context, id string, meta gameMeta) []byte {
	// Leave at least a minute for the final browser pass and publication.
	deadline := time.Now().Add(3 * time.Minute)
	if end, ok := ctx.Deadline(); ok && end.Add(-time.Minute).Before(deadline) {
		deadline = end.Add(-time.Minute)
	}
	ctx, stop := context.WithDeadline(ctx, deadline)
	defer stop()
	tracks, err := suno.Create(ctx, id, suno.Song{Title: meta.Title, Style: meta.SunoStyle, Instrumental: true, Seconds: 60})
	if err != nil {
		slog.Info("Game soundtrack fell back to Scrimshaw", "job", id, "error", err)
		return nil
	}
	for _, track := range tracks {
		if v1.SongURL(track.URL) {
			audio, err := suno.DownloadMP3(ctx, track.URL, 4<<20)
			if err == nil {
				return audio
			}
		}
	}
	slog.Info("No downloadable Suno game soundtrack", "job", id)
	return nil
}
