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
	// Give Codex and its one repair pass a shared budget, leaving time for sound and publishing.
	authorCtx, stopAuthor := context.WithTimeout(ctx, v1.GameAuthorTimeout)
	defer stopAuthor()
	var bundle botbin.GameBundle
	var meta gameMeta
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
	for range 2 {
		if phase("building") != nil {
			return fail("unavailable")
		}
		if issue != "" && activity != nil {
			if err := activity(v1.GameActivity{Kind: "repair"}); err != nil {
				return fail("unavailable")
			}
		}
		if reason := r.author(authorCtx, dir, job, issue, activity); reason != "" {
			return fail(reason)
		}
		if phase("testing") != nil {
			return fail("unavailable")
		}
		bundle, meta, err = readAuthored(dir)
		bundle.Images = job.Images
		if err == nil {
			err = r.testBundle(ctx, dir, bundle, meta)
			var invalid botbin.InvalidGame
			if err != nil && !errors.As(err, &invalid) {
				return fail("botbin")
			}
		}
		if err == nil {
			break
		}
		issue = err.Error()
	}
	stopAuthor()
	if err != nil {
		slog.Info("Game validation failed", "job", job.ID, "check", issue)
		return fail("validation")
	}
	if phase("audio") != nil {
		return fail("unavailable")
	}
	bundle.Effects = make(map[string][]byte)
	for _, effect := range meta.Effects {
		if ctx.Err() != nil {
			return fail("unavailable")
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
		bundle.Soundtrack = gameSoundtrack(ctx, job.ID, meta)
	}
	if len(bundle.Effects) != 0 || len(bundle.Soundtrack) != 0 {
		if phase("testing") != nil {
			return fail("unavailable")
		}
		// Check playback of the final bundled audio, keeping independently working assets.
		if err := r.testBundle(ctx, dir, bundle, meta); err != nil {
			slog.Info("Game audio validation fell back", "job", job.ID, "check", err)
			if len(bundle.Soundtrack) != 0 {
				bundle.Soundtrack = nil
				err = r.testBundle(ctx, dir, bundle, meta)
			}
			if err != nil {
				bundle.Effects = nil
				if err := r.testBundle(ctx, dir, bundle, meta); err != nil {
					return fail("validation")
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
		return fail("unavailable")
	}
	receipt, err := r.Publisher.Publish(ctx, job.ID, bundle)
	if err != nil {
		slog.Info("Game publication will be reconciled", "job", job.ID, "error", err)
		return fail("botbin")
	}
	return published(job.ID, receipt, reason)
}

func (r *Runner) testBundle(ctx context.Context, dir string, bundle botbin.GameBundle, meta gameMeta) error {
	preview, err := r.Publisher.Preview(ctx, bundle)
	if err != nil {
		return err
	}
	if err := r.smoke(ctx, dir, preview, meta, len(bundle.Effects), len(bundle.Soundtrack) > 0, len(bundle.Images)); err != nil {
		return botbin.InvalidGame(err.Error())
	}
	return nil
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
