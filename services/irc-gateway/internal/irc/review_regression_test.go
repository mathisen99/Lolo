package irc

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/modelpolicy"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func TestConfirmedDeliverablesSurviveReplyFailure(t *testing.T) {
	const paste = "https://botbin.net/paste/Abcdef123456"
	const track = "https://botbin.net/paste/Zxcvbn123456"
	for _, tc := range []struct{ name, failure, answer string }{
		{"normal with omitted track", "", "The track and companion paste are ready."},
		{"normal with included track", "", "Here is the track: " + track + "."},
		{"timeout", "timeout", ""},
		{"provider outage", "provider_unavailable", ""},
		{"oversized", "", strings.Repeat("Long text. ", 200)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := fixture(t)
			s := newSession(g, &wire{outgoing: make(chan string, 16)}, "review")
			s.ai = newAI(t.Context())
			s.ready = true
			for _, line := range []string{":Lolo!u@host JOIN #room", ":Mira!i@host JOIN #room"} {
				if err := s.handle(girc.ParseEvent(line)); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			q := &question{key: "#room", nick: "Mira", mask: "mira!i@host", room: s.info["#room"], ctx: ctx, stop: cancel, started: time.Now(),
				request: v1.Request{ID: "mix", Channel: "#room", Ask: v1.Line{Speaker: "Mira"}}, pasteURL: paste, artifactURLs: []string{track, paste}}
			s.ai.active[q.request.ID] = q
			if tc.failure == "timeout" {
				cancel()
				s.tickAI(time.Now())
			} else {
				s.completeAI(completion{id: q.request.ID, reply: v1.Reply{ID: q.request.ID, Answer: tc.answer, Failure: tc.failure}})
			}
			delivery := strings.Join(q.lines, " ")
			if strings.Count(delivery, paste) != 1 || strings.Count(delivery, track) != 1 {
				t.Fatal(q.lines)
			}
		})
	}
}

func TestPublicationReceiptCanBeRetried(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{}, "review")
	if _, err := g.DB.Exec("INSERT INTO users VALUES(?,?,'admin')", g.DB.Network, "mira!i@host"); err != nil {
		t.Fatal(err)
	}
	q := &question{key: "#room", mask: "mira!i@host", ctx: t.Context(), started: time.Now(), request: v1.Request{ID: "publication", Channel: "#room", Tools: true}}
	s.advertiseTools(q)
	call := v1.ToolCall{RequestID: q.request.ID, Name: toolspec.PublishPage.Name, CallID: "result", Round: 1, Phase: "authorize"}
	if got := s.externalCall(q, call); got.Status != "ok" {
		t.Fatal(got)
	}
	if _, err := g.DB.Exec("CREATE TRIGGER fail_page BEFORE INSERT ON page_receipts BEGIN SELECT RAISE(ABORT, 'fixture'); END"); err != nil {
		t.Fatal(err)
	}
	call.Phase, call.Status, call.Detail = "finish", "ok", "https://botbin.net/site/aa1234567890"
	if got := s.externalCall(q, call); got.Status != "storage_unavailable" || q.pasteURL != "" || q.executions[call.CallID].done {
		t.Fatal(got, q.pasteURL, q.executions)
	}
	var count int
	if err := g.DB.QueryRow("SELECT count(*) FROM artifact_receipts WHERE build=?", q.request.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	if _, err := g.DB.Exec("DROP TRIGGER fail_page"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if got := s.externalCall(q, call); got.Status != "ok" {
			t.Fatal(got)
		}
	}
	if err := g.DB.QueryRow("SELECT count(*) FROM artifact_receipts WHERE build=?", q.request.ID).Scan(&count); err != nil || count != 1 || len(q.artifactURLs) != 1 || q.pasteURL != call.Detail {
		t.Fatal(count, err, q.artifactURLs)
	}
	call.Detail = "https://botbin.net/site/bb1234567890"
	if got := s.externalCall(q, call); got.Status != "not_permitted" {
		t.Fatal(got)
	}
}

func TestReviewRequestsUseReadOnlyToolsAndActualOutcomes(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{}, "review")
	now := time.Now()
	const mask = "mira!i@host"
	const room = "#room"
	q := &question{key: room, mask: mask, ctx: t.Context(), started: now, request: v1.Request{ID: "review", Channel: room, Tools: true}}
	def := modelpolicy.Default()
	q.request.ModelDefault = &def
	s.advertiseTools(q)
	log := func(id, channel, who, name, outcome, reason string, at time.Time) {
		t.Helper()
		if err := g.DB.BillRequest(id, who, channel, at); err != nil {
			t.Fatal(err)
		}
		s.activity(&question{request: v1.Request{ID: id, Channel: channel}, started: at}, name, "Scope check for create_game", state.Event{Outcome: outcome, Detail: reason})
	}
	log("denied", room, mask, "authorization", v1.ExplicitRequestRequired, "extra_side_effect", now.Add(-time.Minute))
	log("another-room", "#other", mask, "failure", "worker_unavailable", "", now)
	log("another-person", room, "mira!i@other", "failure", "provider_unavailable", "", now)
	if err := g.DB.BillRequest(q.request.ID, mask, room, now); err != nil {
		t.Fatal(err)
	}
	if _, err := g.DB.Exec("INSERT INTO delivered_answers VALUES('denied')"); err != nil {
		t.Fatal(err)
	}
	if err := g.Journal.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	previous, err := g.DB.PreviousFailure(t.Context(), room, mask, q.request.ID, now)
	if err != nil || previous == nil || previous.Outcome != v1.ExplicitRequestRequired || len(previous.Steps) != 1 || previous.Steps[0].Reason != "extra_side_effect" {
		t.Fatal(previous, err)
	}
	log("undelivered", room, mask, "failure", "worker_unavailable", "", now.Add(-time.Second))
	if err := g.Journal.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	previous, err = g.DB.PreviousFailure(t.Context(), room, mask, q.request.ID, now)
	if err != nil || previous == nil || previous.Outcome != "worker_unavailable" {
		t.Fatal(previous, err)
	}
	args, _ := json.Marshal(modelpolicy.Route{ReviewPrevious: true})
	// Review intent is honored even when the previous outcome was unavailable.
	result := s.modelPhase(q, v1.ToolCall{Phase: "model_route", Arguments: args})
	if result.Status != "ok" || !q.models.plan.ReviewPrevious || q.request.ToolAccess.Has(toolspec.Reminders.Name, "create") || !q.request.ToolAccess.Has(toolspec.BotStatus.Name, "") {
		t.Fatal(result, q.request.ToolAccess)
	}
}

func TestGameRecoveryRetriesAndQueueContinues(t *testing.T) {
	g := fixture(t)
	owner, room := "mira!i@host", "#games"
	if _, err := g.DB.Exec("INSERT INTO users VALUES(?,?,'owner')", g.DB.Network, owner); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, message := range []string{"recover", "queued", "disabled"} {
		if _, err := g.DB.QueueGame(t.Context(), room, owner, "Mira", message, "Build a game", false, now); err != nil {
			t.Fatal(err)
		}
	}
	task, err := g.DB.ClaimGame(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.DB.GameStage(t.Context(), task.ID, "recovering", now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	var probes, builds int
	worker := scriptedGameWorker{
		find: func(_ context.Context, id string) (v1.GameUpdate, error) {
			probes++
			if id != task.ID {
				t.Fatalf("unexpected recovery ID %q", id)
			}
			if probes == 1 {
				return v1.GameUpdate{}, errors.New("temporary outage")
			}
			return v1.GameUpdate{ID: id, Stage: "done", URL: "https://botbin.net/site/aa1234567890", ExpiresAt: now.Add(time.Hour)}, nil
		},
		build: func(_ context.Context, job v1.GameJob, report func(v1.GameUpdate) error) error {
			builds++
			if job.ID == task.ID {
				t.Fatal("started a second build for the recovering task")
			}
			return report(v1.GameUpdate{ID: job.ID, Stage: "failed", Reason: "codex"})
		},
	}
	if err := g.stepGameJobs(t.Context(), worker); err != nil {
		t.Fatal(err)
	}
	status := func(number int64) state.GameTask {
		t.Helper()
		got, err := g.DB.GameStatus(t.Context(), number, room, owner)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if builds != 1 || status(1).Stage != "recovering" || status(2).Stage != "failed" {
		t.Fatal(builds, status(1), status(2))
	}
	if err := g.DB.SetToolRule(state.Actor{Mask: owner}, toolspec.CreateGame.Name, "off"); err != nil {
		t.Fatal(err)
	}
	if err := g.stepGameJobs(t.Context(), worker); err != nil {
		t.Fatal(err)
	}
	if probes != 1 || builds != 1 || status(3).Reason != "not_permitted" {
		t.Fatal(probes, builds, status(3))
	}
	if err := g.DB.DeferGameRecovery(t.Context(), task.ID, now.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := g.stepGameJobs(t.Context(), worker); err != nil {
		t.Fatal(err)
	}
	if probes != 2 || builds != 1 || status(1).Stage != "done" {
		t.Fatal(probes, builds, status(1))
	}
}

func TestAdministrativeToolFloorMatchesHandlers(t *testing.T) {
	g := fixture(t)
	owner := "mira!i@host"
	if _, err := g.DB.Exec("INSERT INTO users VALUES(?,?,'owner')", g.DB.Network, owner); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []toolspec.Definition{toolspec.ChannelChange, toolspec.RoleChange} {
		if err := g.DB.SetToolRule(state.Actor{Mask: owner}, tool.Name, "normal"); !errors.Is(err, state.ErrInvalidRule) {
			t.Fatal(tool.Name, err)
		}
		legacy := toolspec.Policy{tool.Name: toolspec.Normal}
		if legacy.Grants("normal").Has(tool.Name, "") || !legacy.Grants("admin").Has(tool.Name, "") {
			t.Fatal(tool.Name, legacy)
		}
	}
}

func TestRetriedFileHasOnePublicReceipt(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{}, "test")
	q := &question{key: "#room", ctx: t.Context(), mask: "tester!u@host", request: v1.Request{ID: "files", Channel: "#room"}, started: time.Now(), executions: map[string]execution{}}
	for _, id := range []string{"first", "retry"} {
		c := v1.ToolCall{RequestID: "files", Name: toolspec.Files.Name, Operation: "publish", Phase: "finish", CallID: id, Status: "ok", Detail: "https://botbin.net/paste/Abcdef123456"}
		if got := s.finishExternalCall(q, execution{name: c.Name, start: time.Now()}, c); got.Status != "ok" {
			t.Fatal(got)
		}
	}
	if err := g.Journal.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	log, err := g.DB.TaskLog(t.Context(), state.TaskRef{ID: "files"}, "#room", 0, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, e := range log.Events {
		if e.Kind == "published" {
			count++
			if e.Tool != toolspec.Files.Name || e.Status != "published" {
				t.Fatal(e)
			}
		}
	}
	if count != 1 {
		t.Fatal(log.Events)
	}
}
