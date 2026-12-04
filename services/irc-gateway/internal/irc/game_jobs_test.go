package irc

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
)

type scriptedGameWorker struct {
	*testWorker
	build func(context.Context, v1.GameJob, func(v1.GameUpdate) error) error
	find  func(context.Context, string) (v1.GameUpdate, error)
}

func (w scriptedGameWorker) RunGame(ctx context.Context, job v1.GameJob, report func(v1.GameUpdate) error) error {
	return w.build(ctx, job, report)
}

func (w scriptedGameWorker) GameReceipt(ctx context.Context, id string) (v1.GameUpdate, error) {
	return w.find(ctx, id)
}

func TestGameTimeoutNoticesDistinguishDeadlines(t *testing.T) {
	for reason, want := range map[string]string{
		v1.GameReasonAuthorTimeout: "Codex reached its 30-minute authoring deadline.",
		v1.GameReasonBuildTimeout:  "The 40-minute game build deadline expired.",
		"timeout":                  "The game reached a time limit.",
	} {
		if got := v1.GameFailureText(reason); got != want {
			t.Errorf("%s: got %q, want %q", reason, got, want)
		}
	}
}

func TestBackgroundGameLeavesIRCAndChatResponsive(t *testing.T) {
	g := fixture(t)
	g.Config.GameJobs = true
	if _, err := g.DB.Exec("INSERT INTO users(network,mask,role) VALUES(?,?,'owner')", g.DB.Network, "mira!i@h"); err != nil {
		t.Fatal(err)
	}
	if _, err := g.DB.QueueGame(t.Context(), "#test-room", "mira!i@h", "Mira", "fixture", "A fox puzzle", true, time.Now()); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	started := make(chan v1.GameJob, 1)
	release := make(chan struct{})
	w := scriptedGameWorker{
		testWorker: &testWorker{calls: make(chan modelCall, 2)},
		build: func(ctx context.Context, job v1.GameJob, update func(v1.GameUpdate) error) error {
			if _, limited := ctx.Deadline(); limited {
				t.Error("gateway imposed a build deadline")
			}
			if err := update(v1.GameUpdate{ID: job.ID, Stage: "building"}); err != nil {
				return err
			}
			for _, text := range []string{"I built the game board.", "Bearer fixture-credential"} {
				if err := update(v1.GameUpdate{ID: job.ID, Activity: &v1.GameActivity{Kind: "message", Text: text}}); err != nil {
					return err
				}
			}
			started <- job
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-release:
			}
			for _, stage := range []string{"testing", "building", "testing", "publishing"} {
				if err := update(v1.GameUpdate{ID: job.ID, Stage: stage}); err != nil {
					return err
				}
			}
			return update(v1.GameUpdate{ID: job.ID, Stage: "done", URL: "https://botbin.net/site/aa1234567890", ExpiresAt: time.Now().Add(24 * time.Hour)})
		},
	}
	g.Worker = w
	done := make(chan struct{})
	go func() { defer close(done); g.runGameJobs(ctx, w) }()
	defer func() { stop(); <-done }()
	join := func() *link {
		l := connect(t, g)
		l.send(t, ":net 001 Lolo :welcome")
		if got := l.read(t); got != "JOIN #test-room" {
			t.Fatal(got)
		}
		l.send(t, ":Lolo!b@home JOIN #test-room")
		l.read(t) // WHO
		l.read(t) // MODE
		return l
	}
	l := join()
	select {
	case job := <-started:
		if !job.Suno || job.Brief != "A fox puzzle" {
			t.Fatal(job)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("game did not run")
	}
	var messages int
	var latest string
	if err := g.DB.QueryRow(`SELECT count(*),coalesce(max(body),'') FROM events
		WHERE component='games' AND name='game.codex' AND request_id='game-1'`).Scan(&messages, &latest); err != nil ||
		messages != 1 || latest != "I built the game board." {
		t.Fatalf("live commentary = %d, %q, err = %v", messages, latest, err)
	}
	l.send(t, "PING :background-job")
	if got := l.read(t); got != "PONG :background-job" {
		t.Fatal(got)
	}
	l.send(t, ":Bob!i@else PRIVMSG #test-room :Lolo are you free?")
	select {
	case call := <-w.calls:
		call.answer <- v1.Reply{Answer: "Yes."}
	case <-time.After(time.Second):
		t.Fatal("chat blocked by the game")
	}
	if got := l.read(t); !strings.Contains(got, "Bob: Yes.") {
		t.Fatal(got)
	}
	l.cancel()
	l.read(t) // QUIT
	l.end(t)
	close(release)
	l = join()
	if got := l.read(t); !strings.Contains(got, "Game task #1 ready · https://botbin.net/site/aa1234567890 · Game build recovered. Codex now repairs failed checks automatically.") {
		t.Fatal(got)
	}
	for expires := time.Now().Add(time.Second); ; time.Sleep(10 * time.Millisecond) {
		var n int
		if err := g.DB.QueryRow("SELECT notified FROM game_jobs WHERE number=1").Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 1 {
			break
		}
		if time.Now().After(expires) {
			t.Fatal("IRC writer did not acknowledge the completion")
		}
	}
	l.cancel()
	l.read(t)
	l.end(t)
}

func TestGameToolsAreScopedToTheVerifiedOwnerAndRoom(t *testing.T) {
	g := fixture(t)
	wire := &wire{outgoing: make(chan string, 20)}
	s := newSession(g, wire, "fixture")
	s.ready = true
	for _, line := range []string{
		":Lolo!u@host JOIN #games", ":Lolo!u@host JOIN #other",
		":Mira!i@h JOIN #games", ":Mira!i@h JOIN #other", ":Mod!i@h JOIN #games", ":Bob!i@h JOIN #games",
	} {
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	owner := "mira!i@h"
	if _, err := g.DB.Exec(`INSERT INTO users VALUES(?,?,'owner'),(?,?,'admin')
		ON CONFLICT(network,mask) DO UPDATE SET role=excluded.role`, g.DB.Network, owner, g.DB.Network, "mod!i@h"); err != nil {
		t.Fatal(err)
	}
	create := map[string]string{"brief": "Make a fox puzzle.", "soundtrack": "suno"}
	look := map[string]string{"number": ""}
	choose := func(room, mask string, spec toolspec.Definition, args map[string]string, want string) v1.ToolResult {
		t.Helper()
		result := modelChoice(t, s, room, mask, spec.Name, args)
		if result.Status != want {
			t.Fatalf("%s for %s: %v, want %s", spec.Name, mask, result, want)
		}
		return result
	}
	choose("#games", owner, toolspec.CreateGame, create, "not_permitted")
	g.Config.GameJobs = true
	// Normal or admin access cannot be granted by changing stored policies.
	for _, spec := range []toolspec.Definition{toolspec.CreateGame, toolspec.GameTask} {
		if _, err := g.DB.Exec("INSERT INTO tool_policy VALUES(?,?,'normal')", g.DB.Network, spec.Name); err != nil {
			t.Fatal(err)
		}
		args := look
		if spec.Name == toolspec.CreateGame.Name {
			args = create
		}
		for _, mask := range []string{"mod!i@h", "bob!i@h"} {
			choose("#games", mask, spec, args, "not_permitted")
		}
	}
	choose("#games", owner, toolspec.CreateGame, create, "ok")
	choose("#games", owner, toolspec.CreateGame, create, "ok")
	task, err := g.DB.GameStatus(t.Context(), 0, "#games", owner)
	if err != nil || task.Number != 1 || task.Brief != create["brief"] || !task.Suno {
		t.Fatal(task, err)
	}
	choose("#other", owner, toolspec.GameTask, look, "game_task_not_found")
	lookup := choose("#games", owner, toolspec.GameTask, look, "ok")
	if data := lookup.Data.(map[string]any); data["number"] != int64(1) || data["stage"] != "queued" {
		t.Fatal(lookup)
	}
}

func TestGameRecoveryFindsPublicationWithoutAnotherBuild(t *testing.T) {
	g := fixture(t)
	ctx := t.Context()
	owner := "mira!i@h"
	if _, err := g.DB.Exec("INSERT INTO users(network,mask,role) VALUES(?,?,'owner')", g.DB.Network, owner); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, message := range []string{"one", "two", "three"} {
		if _, err := g.DB.QueueGame(ctx, "#test-room", owner, "Mira", message, "build a puzzle", false, now); err != nil {
			t.Fatal(err)
		}
	}
	first, err := g.DB.ClaimGame(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	lostResponse := scriptedGameWorker{build: func(_ context.Context, job v1.GameJob, report func(v1.GameUpdate) error) error {
		if err := report(v1.GameUpdate{ID: job.ID, Stage: "publishing"}); err != nil {
			return err
		}
		return errors.New("connection closed before publication receipt")
	}}
	if err = g.buildGame(ctx, lostResponse, first); err != nil {
		t.Fatal(err)
	}
	recovering, err := g.DB.GameForRecovery(ctx)
	if err != nil || recovering.ID != first.ID {
		t.Fatal(recovering, err)
	}
	if _, err = g.DB.ClaimGame(ctx, now); err != nil {
		t.Fatal(err)
	}
	if err = g.DB.RecoverGames(ctx, now); err != nil {
		t.Fatal(err)
	}
	worker := scriptedGameWorker{
		build: func(context.Context, v1.GameJob, func(v1.GameUpdate) error) error {
			return errors.New("publication should be reconciled before another build")
		},
		find: func(_ context.Context, id string) (v1.GameUpdate, error) {
			return v1.GameUpdate{ID: id, Stage: "done", URL: "https://botbin.net/site/aa1234567890", ExpiresAt: now.Add(time.Hour)}, nil
		},
	}
	if err := g.stepGameJobs(ctx, worker); err != nil {
		t.Fatal(err)
	}
	for idx, want := range []string{"done", "interrupted", "queued"} {
		task, err := g.DB.GameStatus(ctx, int64(idx+1), "#test-room", owner)
		if err != nil || task.Stage != want {
			t.Fatal(task, err)
		}
	}
}

func TestQueuedArtworkSurvivesRetry(t *testing.T) {
	g := fixture(t)
	ctx := t.Context()
	const owner = "mira!i@h"
	if _, err := g.DB.Exec("INSERT INTO users VALUES(?,?,'owner')", g.DB.Network, owner); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := g.DB.QueueGame(ctx, "#fixture", owner, "Mira", "msg", "Paint", false, time.Now(), buf.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		task, err := g.DB.ClaimGame(ctx, time.Now())
		if err != nil || len(task.Images) != 1 || !bytes.Equal(task.Images[0], buf.Bytes()) {
			t.Fatal("lost original game artwork", err)
		}
		if i == 0 {
			err = g.DB.GameStage(ctx, task.ID, "queued", time.Now())
		} else {
			err = g.DB.FinishGame(ctx, v1.GameUpdate{ID: task.ID, Stage: "failed", Reason: "validation"}, time.Now())
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	var remaining int
	if err := g.DB.QueryRow("SELECT count(*) FROM game_images").Scan(&remaining); err != nil || remaining != 0 {
		t.Fatal(remaining, err)
	}
}
