package irc

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

type progressWorker struct {
	*testWorker
	notes  chan v1.ProgressRequest
	output chan string
}

func (w *progressWorker) Progress(ctx context.Context, q v1.ProgressRequest) (v1.ProgressReply, error) {
	select {
	case w.notes <- q:
	case <-ctx.Done():
		return v1.ProgressReply{}, ctx.Err()
	}
	select {
	case line := <-w.output:
		return v1.ProgressReply{ID: q.ID, Text: line}, nil
	case <-ctx.Done():
		return v1.ProgressReply{}, ctx.Err()
	}
}
func TestProgressAndFinalDelivery(t *testing.T) {
	g := fixture(t)
	w := &progressWorker{&testWorker{make(chan modelCall, 4), make(chan v1.Paste, 1)}, make(chan v1.ProgressRequest, 4), make(chan string, 4)}
	g.Worker = w
	g.toolRequests = make(chan lookup)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := newSession(g, &wire{outgoing: make(chan string, 16), aiOut: make(chan aiPacket, 8)}, "test")
	s.ai = newAI(ctx)
	s.ready = true
	feed := func(line string) {
		t.Helper()
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	feed(":Lolo!b@local JOIN #test-room")
	for _, pair := range [][2]string{{"mira!i@host", "English"}, {"rui!i@host", "Swedish"}} {
		if err := g.DB.SetPreference(ctx, pair[0], pair[0], "language", pair[1]); err != nil {
			t.Fatal(err)
		}
	}
	feed(":Mira!i@host PRIVMSG #test-room :Lolo draw a mural")
	c := <-w.calls
	if c.q.Facts.ReplyPreferences["language"] != "English" {
		t.Fatal(c.q.Facts)
	}
	q := s.ai.active[c.q.ID]
	q.models = &questionModels{} // The model has selected an active reply.
	tool := v1.ToolCall{RequestID: q.request.ID, Round: 1, CallID: "image", Phase: "authorize", Name: toolspec.Image.Name, Operation: "create", ProgressSubject: "mural", Detail: "private diagnostic label"}
	ack := make(chan v1.ToolResult, 1)
	s.toolLookup(lookup{q.ctx, tool, ack})
	if r := <-ack; r.Status != "ok" {
		t.Fatal(r)
	}
	s.tickAI(q.started.Add(45*time.Second - time.Millisecond))
	if q.progress.ctx != nil {
		t.Fatal("fast replies started progress")
	}
	feed(":Lee!i@host PRIVMSG #test-room :Lolo hello")
	w.nextCall(t)
	feed(":Rui!i@host PRIVMSG #test-room :Lolo check the receipts")
	s.tickAI(q.started.Add(45 * time.Second))
	if q.progress.ctx == nil || s.ai.queue[0].progress.ctx != nil {
		t.Fatal("only decided work should qualify at 45 seconds")
	}
	s.tickAI(s.ai.queue[0].started.Add(progressDelay - time.Millisecond))
	if s.ai.queue[0].progress.ctx != nil {
		t.Fatal("queued work reported before its wait threshold")
	}
	s.tickAI(time.Now().Add(progressDelay))
	select {
	case n := <-w.notes:
		if n.Question != "draw a mural" || n.Queued || n.ActiveTool == nil || *n.ActiveTool != (v1.ProgressTool{Name: toolspec.Image.Name, Operation: "create", Subject: "mural"}) || n.ReplyPreferences["language"] != "English" {
			t.Fatal(n)
		}
	case <-time.After(time.Second):
		t.Fatal("missing active progress")
	}
	if s.ai.queue[0].progress.ctx != nil {
		t.Fatal("undecided queued mention scheduled progress")
	}
	w.output <- "I’m drawing the mural."
	{
		until := time.Now().Add(2 * time.Second)
		for {
			s.tickAI(time.Now().Add(progressDelay))
			select {
			case p := <-s.w.aiOut:
				if !strings.HasPrefix(p.id, "progress/") || !strings.HasPrefix(p.line, "PRIVMSG #test-room :I’m drawing") {
					t.Fatal(p)
				}
				s.writtenAI(p.id)
			default:
				if time.Now().After(until) {
					t.Fatal("no progress")
				}
				time.Sleep(time.Millisecond)
				continue
			}
			break
		}
	}
	tool.Phase, tool.Status, tool.Detail = "finish", "ok", ""
	s.toolLookup(lookup{q.ctx, tool, ack})
	if r := <-ack; r.Status != "ok" {
		t.Fatal(r)
	}
	c.answer <- v1.Reply{Answer: "one\ntwo\nthree"}
	s.completeAI(<-s.ai.events)
	for _, line := range []string{"Mira: one", "two", "three"} {
		s.tickAI(time.Now())
		p := <-s.w.aiOut
		if p.id != q.request.ID || !strings.HasSuffix(p.line, ":"+line) {
			t.Fatal(p.line)
		}
		s.writtenAI(p.id)
	}
	s.tickAI(time.Now())
	next := <-w.calls
	for _, line := range next.q.History {
		if strings.Contains(line.Text, "drawing the mural") {
			t.Fatal("progress in answer context")
		}
	}
	s.tickAI(time.Now().Add(progressDelay))
	if len(w.notes) != 0 || len(s.w.aiOut) != 0 {
		t.Fatal("duplicate progress on dequeue")
	}
	logResult := executeChoice(t, s, s.ai.active[next.q.ID], toolspec.TaskActivity.Name, map[string]string{
		"view": "inspect", "scope": "channel", "reference": q.request.ID, "query": "", "offset": "",
	})
	log, ok := logResult.Data.(state.TaskActivity)
	if !ok || log.ToolStarts != 1 || log.Tools[toolspec.Image.Name] != 1 {
		t.Fatal(logResult)
	}
	outcomes := map[string]string{}
	for _, event := range log.Events {
		outcomes[event.Kind] = event.Status
	}
	if outcomes["progress"] != "sent" || outcomes["progress_usage"] != "generated" || outcomes["tool_result"] != "ok" {
		t.Fatal(log.Events)
	}
}
func TestSuppressLateProgress(t *testing.T) {
	g := fixture(t)
	w := &progressWorker{&testWorker{make(chan modelCall, 1), make(chan v1.Paste, 1)}, make(chan v1.ProgressRequest, 1), make(chan string)}
	g.Worker = w
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := newSession(g, &wire{outgoing: make(chan string, 8), aiOut: make(chan aiPacket, 4)}, "test")
	s.ai = newAI(ctx)
	s.ready = true
	for _, line := range []string{":Lolo!b@local JOIN #test-room", ":Rui!i@host PRIVMSG #test-room :Lolo what color?"} {
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	c := <-w.calls
	q := s.ai.active[c.q.ID]
	q.executions = map[string]execution{"lookup": {name: "read_page"}}
	s.tickAI(q.started.Add(progressDelay))
	<-w.notes
	c.answer <- v1.Reply{Answer: "Blue."}
	s.completeAI(<-s.ai.events)
	if q.progress.ctx.Err() == nil {
		t.Fatal("late progress still active")
	}
	s.tickAI(time.Now())
	p := <-s.w.aiOut
	if p.id != q.request.ID {
		t.Fatal("progress overtook final")
	}
	s.writtenAI(p.id)
	s.tickAI(time.Now().Add(progressDelay))
	if len(s.w.aiOut) != 0 {
		t.Fatal("progress after final")
	}
}

func TestSlowLookupReconsidersUnsentProgress(t *testing.T) {
	for _, tc := range []struct{ name, secondLine string }{{"sends once", "I’m reading a public source."}, {"stays quiet", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			g := fixture(t)
			w := &progressWorker{&testWorker{calls: make(chan modelCall, 1)}, make(chan v1.ProgressRequest, 2), make(chan string, 2)}
			g.Worker = w
			s := newSession(g, &wire{aiOut: make(chan aiPacket, 2)}, "test")
			s.ready = true
			s.ai = newAI(t.Context())
			defer s.closeAI()
			for _, line := range []string{":Lolo!b@local JOIN #here", ":Mira!i@host PRIVMSG #here :Lolo what changed in the Linux driver?"} {
				if err := s.handle(girc.ParseEvent(line)); err != nil {
					t.Fatal(err)
				}
			}
			q := s.ai.active[w.nextCall(t).q.ID]
			q.executions = map[string]execution{"search": {name: toolspec.Search.Name}}
			now := q.started.Add(45 * time.Second)
			attempt := func(wantTool, response string) {
				t.Helper()
				s.tickProgress(q, now, false)
				select {
				case r := <-w.notes:
					if r.ActiveTool == nil || r.ActiveTool.Name != wantTool || r.WaitSeconds != int(now.Sub(q.started).Seconds()) {
						t.Fatal(r)
					}
				case <-time.After(time.Second):
					t.Fatal("missing progress request")
				}
				w.output <- response
				for until := time.Now().Add(time.Second); q.progress.result != nil; {
					s.tickProgress(q, now, false)
					if time.Now().After(until) {
						t.Fatal("progress result was not processed")
					}
					time.Sleep(time.Millisecond)
				}
			}
			attempt(toolspec.Search.Name, "")
			q.executions = map[string]execution{"read": {name: toolspec.Page.Name, operation: "basic"}}
			now = now.Add(45*time.Second - time.Millisecond)
			s.tickProgress(q, now, false)
			if q.progress.attempts != 1 || len(s.w.aiOut) != 0 {
				t.Fatal("early retry or empty IRC line")
			}
			now = now.Add(time.Millisecond)
			attempt(toolspec.Page.Name, tc.secondLine)
			if tc.secondLine != "" {
				select {
				case packet := <-s.w.aiOut:
					if packet.line != "PRIVMSG #here :"+tc.secondLine {
						t.Fatal(packet.line)
					}
					s.writtenAI(packet.id)
				default:
					t.Fatal("missing IRC update")
				}
			}
			s.tickProgress(q, now.Add(time.Minute), false)
			if q.progress.attempts != 2 || len(s.w.aiOut) != 0 {
				t.Fatal("duplicate update or third attempt")
			}
		})
	}
}

func TestQuickClarificationOnlyDeliversAnswer(t *testing.T) {
	g := fixture(t)
	w := &progressWorker{&testWorker{calls: make(chan modelCall, 1)}, make(chan v1.ProgressRequest, 1), make(chan string, 1)}
	g.Worker = w
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := newSession(g, &wire{outgoing: make(chan string, 8), aiOut: make(chan aiPacket, 4)}, "test")
	s.ai = newAI(ctx)
	s.ready = true
	for _, line := range []string{":Lolo!b@local JOIN #test-room", ":ExampleRelay!i@host PRIVMSG #test-room :Lolo: has anyone heard from Dana?"} {
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	c := <-w.calls
	q := s.ai.active[c.q.ID]
	for _, elapsed := range []time.Duration{4 * time.Second, 30 * time.Second, progressDelay, progressDelay + time.Second} {
		s.tickAI(q.started.Add(elapsed))
		if q.progress.ctx != nil {
			t.Fatal("started a progress call while waiting for a simple answer", elapsed)
		}
	}
	c.answer <- v1.Reply{Answer: "Do you mean whether Dana is around?"}
	s.completeAI(<-s.ai.events)
	s.tickAI(q.started.Add(progressDelay))
	p := <-s.w.aiOut
	if p.id != q.request.ID || !strings.Contains(p.line, "Dana") {
		t.Fatal(p)
	}
	s.writtenAI(p.id)
	s.tickAI(q.started.Add(time.Minute))
	if len(w.notes) != 0 || len(s.w.aiOut) != 0 {
		t.Fatal("quick clarification produced a status")
	}
}

func TestProgressCannotHighlightParticipants(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{aiOut: make(chan aiPacket, 1)}, "test")
	s.ready = true
	for _, raw := range []string{":Lolo!b@local JOIN #here", ":Asker!u@a JOIN #here", ":Peer!u@b JOIN #here"} {
		if err := s.handle(girc.ParseEvent(raw)); err != nil {
			t.Fatal(err)
		}
	}
	for _, note := range []string{"Asker: checking the details.", "Checking the details for **pEeR**."} {
		ctx, cancel := context.WithCancel(t.Context())
		result := make(chan v1.ProgressReply, 1)
		result <- v1.ProgressReply{ID: "ask", Text: note}
		q := &question{ctx: ctx, nick: "Asker", mask: "asker!u@a", key: "#here", room: s.info["#here"], request: v1.Request{ID: "ask"}, progress: progressState{ctx: ctx, cancel: cancel, result: result}}
		s.tickProgress(q, time.Now(), false)
		if q.progress.dispatched || len(s.w.aiOut) > 0 || ctx.Err() == nil {
			t.Fatal(note)
		}
		cancel()
	}
}

func TestProgressExpiresWithObservedCall(t *testing.T) {
	g := fixture(t)
	w := &progressWorker{
		testWorker: &testWorker{calls: make(chan modelCall, 1)},
		notes:      make(chan v1.ProgressRequest, 1),
		output:     make(chan string, 1),
	}
	g.Worker = w
	s := newSession(g, &wire{outgoing: make(chan string, 8), aiOut: make(chan aiPacket, 4)}, "test")
	s.ai = newAI(t.Context())
	s.ready = true
	for _, line := range []string{
		":Lolo!b@local JOIN #test-room",
		":Mira!i@host PRIVMSG #test-room :Lolo https://files.botbin.net/fixture",
	} {
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	q := s.ai.active[w.nextCall(t).q.ID]
	now := q.started.Add(45 * time.Second)
	q.executions = map[string]execution{
		"import": {name: toolspec.Files.Name, operation: "import", start: q.started, done: true, target: "https://files.botbin.net/fixture"},
		"lookup": {name: toolspec.Search.Name, start: now.Add(-3 * time.Second), target: "topic query"},
		"python": {name: toolspec.Python.Name, operation: "offline", start: now.Add(-time.Second), target: "code"},
	}
	s.tickProgress(q, now, false)
	snapshot := <-w.notes
	if snapshot.ActiveTool == nil || snapshot.ActiveTool.Name != toolspec.Search.Name ||
		snapshot.ActiveTool.Operation != "" || q.progress.activeCall != "lookup" {
		t.Fatal(snapshot, q.progress.activeCall)
	}
	w.output <- "I’m checking public references."
	until := time.Now().Add(time.Second)
	for !q.progress.dispatched && time.Now().Before(until) {
		s.tickProgress(q, now, false)
		time.Sleep(time.Millisecond)
	}
	if !q.progress.dispatched {
		t.Fatal("status was not queued")
	}
	packet := <-s.w.aiOut
	result := s.externalCall(q, v1.ToolCall{RequestID: q.request.ID, Name: toolspec.Search.Name, CallID: "lookup", Round: 1, Phase: "finish", Status: "ok"})
	if result.Status != "ok" || packet.ctx.Err() == nil || q.executions["python"].done {
		t.Fatal(result, packet.ctx.Err())
	}
}

func TestProgressTracksAnswerAndPageRedirect(t *testing.T) {
	g := fixture(t)
	g.toolRequests = make(chan lookup)
	w := &progressWorker{&testWorker{calls: make(chan modelCall, 1)}, make(chan v1.ProgressRequest, 2), make(chan string, 2)}
	g.Worker = w
	s := newSession(g, &wire{aiOut: make(chan aiPacket, 2)}, "test")
	s.ai = newAI(t.Context())
	defer s.closeAI()
	s.ready = true
	for _, line := range []string{":Lolo!u@host JOIN #room", ":Reader!i@host PRIVMSG #room :Lolo explain the release schedule"} {
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	q := s.ai.active[w.nextCall(t).q.ID]
	q.models = &questionModels{agents: map[string]int{"main": 0}}
	s.tickProgress(q, q.started.Add(45*time.Second-time.Millisecond), false)
	if q.progress.ctx != nil {
		t.Fatal("model-only work reported early")
	}
	s.tickProgress(q, q.started.Add(45*time.Second), false)
	if r := <-w.notes; !r.Answering || r.ActiveTool != nil || r.Question != "explain the release schedule" {
		t.Fatal(r)
	}
	c := v1.ToolCall{RequestID: q.request.ID, Round: 1, Phase: "authorize", Name: toolspec.Page.Name,
		Operation: "basic", CallID: "page", ProgressSubject: "release schedule", Detail: "raw https://docs.example.org/private?signature=hidden"}
	if r := s.externalCall(q, c); r.Status != "ok" || q.progress.ctx.Err() == nil {
		t.Fatal(r, "tool start should cancel the pending model-only update")
	}
	s.tickProgress(q, q.started.Add(90*time.Second), false)
	r := <-w.notes
	if r.Answering || r.ActiveTool == nil || *r.ActiveTool != (v1.ProgressTool{Name: toolspec.Page.Name, Operation: "basic", Site: "example.org", Subject: "release schedule"}) {
		t.Fatal(r)
	}
	c.Detail = "https://archive.example.net/private"
	if ack := s.externalCall(q, c); ack.Status != "ok" || q.progress.ctx.Err() == nil || q.executions[c.CallID].site != "example.net" {
		t.Fatal(ack, "redirect should cancel the note for the old site")
	}
}

func TestProgressPrivateDetails(t *testing.T) {
	s := newSession(fixture(t), &wire{}, "test")
	q := &question{request: v1.Request{Ask: v1.Line{Text: "Check the release schedule at https://example.org/private?key=hidden or contact foo@example.org"}}}
	for _, phrase := range []string{"private", "hidden", "foo", "example.org", "from an earlier message", "lease", "example.org/private"} {
		if got := s.progressSubject(q, phrase); got != "" {
			t.Fatal("unverified subject", got)
		}
	}
	for _, detail := range []string{"https://user:pass@example.org", "https://127.0.0.1/x", "metadata https://host.internal", "https://localhost", "private query"} {
		if site := progressPageSite(detail); site != "" {
			t.Fatal("unexpected site", site)
		}
	}
	for _, line := range []string{"Checking another.org.", "Checking docs.example.org.", "Checking example.org/private.", "Checking example.org?key=hidden.", "Reading foo@example.org."} {
		if progressSitesAllowed(line, "example.org") {
			t.Fatal(line)
		}
	}
	if !progressSitesAllowed("I'm checking example.org for the release schedule.", "example.org") {
		t.Fatal("verified bare site should be allowed")
	}
}
