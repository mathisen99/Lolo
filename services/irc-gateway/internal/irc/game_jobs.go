package irc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

type gameWorker interface {
	RunGame(context.Context, v1.GameJob, func(v1.GameUpdate) error) error
	GameReceipt(context.Context, string) (v1.GameUpdate, error)
}

func (g *Gateway) runGameJobs(ctx context.Context, worker gameWorker) {
	if err := g.DB.RecoverGames(ctx, time.Now()); err != nil {
		g.Journal.Emit(state.Event{Level: "ERROR", Component: "games", Name: "game.recover", Summary: "Could not recover game tasks"})
		return
	}
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := g.stepGameJobs(ctx, worker); err != nil && !errors.Is(err, sql.ErrNoRows) && ctx.Err() == nil {
			g.Journal.Emit(state.Event{Level: "ERROR", Component: "games", Name: "game.task", Summary: "Could not advance game tasks"})
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
}

func (g *Gateway) stepGameJobs(ctx context.Context, worker gameWorker) error {
	recovering, err := g.DB.GameForRecovery(ctx)
	probed := err == nil
	if probed {
		resolved, err := g.recoverGame(ctx, worker, recovering)
		if resolved || err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	task, err := g.DB.ClaimGame(ctx, time.Now())
	if probed && errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return g.buildGame(ctx, worker, task)
}

func (g *Gateway) recoverGame(ctx context.Context, worker gameWorker, task state.GameTask) (bool, error) {
	probe, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	receipt, err := worker.GameReceipt(probe, task.ID)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	now := time.Now()
	if err != nil || receipt.ID != task.ID || (!receipt.Published() && receipt.Stage != "missing") {
		return false, g.DB.DeferGameRecovery(ctx, task.ID, now.Add(15*time.Second))
	}
	if receipt.Published() {
		return true, g.DB.FinishGame(ctx, receipt, now)
	}
	// A missing receipt is definitive only after allowing the publisher to settle.
	if now.Sub(time.UnixMilli(task.Updated)) >= 40*time.Second {
		return true, g.DB.FinishGame(ctx, v1.GameUpdate{ID: task.ID, Stage: "interrupted", Reason: "botbin"}, now)
	}
	return false, nil
}

func (g *Gateway) buildGame(ctx context.Context, worker gameWorker, task state.GameTask) error {
	role, err := g.DB.Role(task.Owner)
	if err != nil {
		return errors.Join(err, g.DB.GameStage(ctx, task.ID, "queued", time.Now()))
	}
	policy, err := g.DB.ToolPolicy()
	if err != nil {
		return errors.Join(err, g.DB.GameStage(ctx, task.ID, "queued", time.Now()))
	}
	if !policy.Allows(role, toolspec.CreateGame.Name, "") {
		return g.DB.FinishGame(ctx, v1.GameUpdate{ID: task.ID, Stage: "failed", Reason: "not_permitted"}, time.Now())
	}
	stage := "claimed"
	activityCount := 0
	var activityLogErr error
	err = worker.RunGame(ctx, task.GameJob, func(update v1.GameUpdate) error {
		if update.Activity != nil && update.Stage == "" {
			if stage == "building" && activityCount < v1.MaxGameActivities && activityLogErr == nil {
				activityCount++
				activityLogErr = g.recordGameActivity(task, *update.Activity)
			}
			return nil
		}
		switch update.Stage {
		case "busy":
			stage = "queued"
			return g.DB.GameStage(ctx, task.ID, stage, time.Now())
		case "building", "testing", "audio", "publishing":
			stage = update.Stage
			return g.DB.GameStage(ctx, task.ID, stage, time.Now())
		case "done":
			if !update.Published() {
				return errors.New("invalid game publication receipt")
			}
			return g.DB.FinishGame(ctx, update, time.Now())
		case "failed", "unavailable":
			if stage == "publishing" {
				return errors.New("unknown publication outcome")
			}
			stage = "failed"
			if update.Stage == "unavailable" {
				update.Stage, update.Reason = stage, "unavailable"
			}
			return g.DB.FinishGame(ctx, update, time.Now())
		default:
			return errors.New("unexpected game stage")
		}
	})
	if activityLogErr != nil {
		g.Journal.Emit(state.Event{Level: "WARN", Component: "games", Name: "game.log_error", Summary: "Could not record Codex activity"})
	}
	if err == nil || ctx.Err() != nil {
		return err
	}
	if stage == "publishing" {
		return g.DB.GameStage(ctx, task.ID, "recovering", time.Now())
	}
	return g.DB.FinishGame(ctx, v1.GameUpdate{ID: task.ID, Stage: "failed", Reason: "unavailable"}, time.Now())
}

func (s *session) deliverGameNotice(ctx context.Context, now time.Time) error {
	if !s.g.Config.GameJobs || !s.ready || s.upstream.state == "disconnected" || s.sendingGame {
		return nil
	}
	tasks, err := s.g.DB.PendingGameNotices(ctx)
	if err != nil {
		return err
	}
	for _, task := range tasks {
		room := s.info[task.Room]
		if room == nil || !s.allowsChannel(task.Room) || s.members[task.Room][s.fold(s.nick)] == "" {
			continue
		}
		role, err := s.g.DB.Role(task.Owner)
		if err != nil {
			return err
		}
		if role != "owner" {
			continue
		}
		notice := gameCompletionNotice(task, now)
		if task.Stage == "done" && now.UnixMilli() < task.Expires {
			retried, err := s.g.DB.GameHadAnotherBuildPass(task)
			if err != nil {
				return err
			}
			if retried {
				notice += " · Game build recovered. Codex now repairs failed checks automatically."
			}
		}
		line := fmt.Sprintf("PRIVMSG %s :%s: %s", task.Room, task.Nick, notice)
		written := func() error { return s.g.DB.GameNotified(task.Number) }
		select {
		case s.w.aiOut <- aiPacket{id: "game-notice", line: line, ctx: ctx, written: written}:
			s.sendingGame = true
		default:
		}
		break
	}
	return nil
}

func gameCompletionNotice(task state.GameTask, now time.Time) string {
	prefix := fmt.Sprintf("Game task #%d ", task.Number)
	switch task.Stage {
	case "done":
		if now.UnixMilli() >= task.Expires {
			return prefix + "finished. The Botbin link has expired."
		}
		text := prefix + "ready · " + task.URL
		switch task.Reason {
		case "local_effects":
			text += " · local effects used"
		case "scrimshaw":
			text += " · Scrimshaw used after Suno failed"
		case "local_audio":
			text += " · Scrimshaw and local effects used"
		}
		return text
	case "failed":
		return prefix + "failed · " + v1.GameFailureText(task.Reason)
	case "interrupted":
		return prefix + "was interrupted. Submit the game again to restart the build."
	}
	return prefix + "finished."
}
