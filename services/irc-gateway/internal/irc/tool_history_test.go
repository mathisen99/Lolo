package irc

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/lrstanley/girc"
	"lolo.local/irc-gateway/internal/state"
	"testing"
	"time"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
)

func TestHistorySearchAcrossLocalMidnight(t *testing.T) {
	s := newSession(fixture(t), &wire{}, "test")
	s.ai = newAI(context.Background())
	loc, err := location("")
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 11, 29, 0, 0, 0, 0, loc)
	q := &question{ctx: context.Background(), key: "#room", mask: "mira!id@trusted", nick: "Mira", room: &channelInfo{}, started: day.Add(19 * time.Hour),
		request: v1.Request{ID: "request", Ask: v1.Line{MessageID: "ask"}, Tools: true}}
	s.info[q.key] = q.room
	s.members[q.key] = map[string]string{"mira": q.mask}
	s.ai.active[q.request.ID] = q
	s.advertiseTools(q)
	if !q.request.HistoryPaging {
		t.Fatal("gateway did not advertise paged history")
	}
	save := func(room, mask, id, text string, at time.Time) {
		t.Helper()
		line := v1.Line{Speaker: "Mira", Person: s.g.DB.MemoryPerson(room, mask), MessageID: id, Text: text}
		if err := s.g.DB.Remember(room, "mira", "", at, line); err != nil {
			t.Fatal(err)
		}
	}
	save(q.key, q.mask, "before", "I wrote yesterday", day.Add(-2*time.Hour))
	// Intentionally insert in reverse order. Server time determines first/last.
	for i := 12; i >= 0; i-- {
		save(q.key, q.mask, fmt.Sprint(i), "?", day.Add(2*time.Hour+time.Duration(i)*time.Second))
	}
	save(q.key, "mira!id@elsewhere", "lookalike", "same nick", day.Add(4*time.Hour))
	save("#another", q.mask, "elsewhere", "other room", day.Add(4*time.Hour))
	save(q.key, q.mask, "ask", "the question itself", q.started.Add(-time.Millisecond))
	save(q.key, q.mask, "later", "after request started", q.started.Add(time.Second))
	save(q.key, q.mask, "late-arrival", "older server time after ask", day.Add(4*time.Hour))

	args := map[string]string{"scope": "self", "keywords": "", "speaker": "", "from": "today", "through": "today", "zone": "", "view": "newest", "offset": ""}
	callID := 0
	call := func() v1.ToolResult {
		t.Helper()
		callID++
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		reply := make(chan v1.ToolResult, 1)
		s.toolLookup(lookup{q.ctx, v1.ToolCall{RequestID: q.request.ID, CallID: fmt.Sprint(callID), Round: 1, Name: toolspec.History.Name, Phase: "execute", Arguments: raw}, reply})
		select {
		case r := <-reply:
			return r
		case done := <-s.historyFinished:
			s.finishHistory(done)
		case <-time.After(time.Second):
			t.Fatal("archive did not finish")
		}
		return <-reply
	}

	// Every lookup is a separate tool call, constrained to the same ask time.
	for page, want := range [][]string{{"12", "11", "10", "9", "8", "7"}, {"6", "5", "4", "3", "2", "1"}, {"0"}} {
		r := call()
		d, ok := r.Data.(map[string]any)
		if !ok || r.Status != "ok" || r.Count != 13 || d["total_matches"] != 13 || d["returned_matches"] != len(want) ||
			d["from_inclusive"] != "2026-11-29T00:00:00+02:00" || d["until_exclusive"] != "2026-11-29T19:00:00+02:00" || d["timezone"] != "Europe/Mariehamn" {
			t.Fatalf("page %d: %+v", page, r)
		}
		for i, line := range d["excerpts"].([]v1.Line) {
			if line.MessageID != want[i] {
				t.Fatalf("page %d: %+v", page, line)
			}
		}
		next, more := d["next_offset"].(string)
		if more != (page < 2) {
			t.Fatalf("page %d continuation %q", page, next)
		}
		args["offset"] = next
	}

	args["view"] = "oldest"
	if r := call(); r.Data.(map[string]any)["excerpts"].([]v1.Line)[0].MessageID != "0" {
		t.Fatal(r)
	}
	args["view"] = "count"
	if r := call(); r.Status != "ok" || r.Count != 13 || r.Data.(map[string]any)["returned_matches"] != 0 {
		t.Fatal(r)
	}
	args["from"], args["through"] = "yesterday", "yesterday"
	if r := call(); r.Count != 1 || r.Data.(map[string]any)["until_exclusive"] != "2026-11-29T00:00:00+02:00" {
		t.Fatal(r)
	}
	args["from"] = "today"
	if r := call(); r.Status != "invalid_date_range" {
		t.Fatal(r)
	}
	args["from"], args["through"] = "today", "today"
	delete(args, "view")
	delete(args, "offset")
	if r := call(); r.Status != "ok" || r.Count != 13 {
		t.Fatal("older worker", r)
	}
}

func TestSlowArchiveKeepsOtherChannelResponsiveAndRechecksAccess(t *testing.T) {
	g := fixture(t)
	worker := &testWorker{calls: make(chan modelCall, 4)}
	g.Worker = worker
	g.toolRequests = make(chan lookup)
	s := newSession(g, &wire{outgoing: make(chan string, 16), aiOut: make(chan aiPacket, 4)}, "fixture")
	ctx, cancel := context.WithCancel(t.Context())
	defer func() { cancel(); s.historyWG.Wait() }()
	s.ai = newAI(ctx)
	s.ready = true
	input := func(line string) {
		t.Helper()
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	input(":Lolo!l@host JOIN #one")
	input(":Lolo!l@host JOIN #two")
	input(":Mira!u@host PRIVMSG #one :Lolo find our discussion")
	q := s.ai.active[worker.nextCall(t).q.ID]
	entered := make(chan struct{})
	release := make(chan struct{})
	s.readArchive = func(ctx context.Context, query state.MemoryQuery) (state.MemoryPage, error) {
		close(entered)
		select {
		case <-release:
			return state.MemoryPage{Total: 1, Matches: []v1.Line{{Text: "fixture excerpt"}}}, nil
		case <-ctx.Done():
			return state.MemoryPage{}, ctx.Err()
		}
	}
	args, _ := json.Marshal(map[string]string{"scope": "channel", "keywords": "discussion", "speaker": "", "zone": "", "from": "", "through": "", "view": "newest", "offset": ""})
	reply := make(chan v1.ToolResult, 1)
	history := v1.ToolCall{RequestID: q.request.ID, Round: 1, Phase: "execute", CallID: "history", Name: toolspec.History.Name, Arguments: args, ProgressSubject: "our discussion"}
	s.toolLookup(lookup{q.ctx, history, reply})
	select {
	case <-entered:
	case r := <-reply:
		t.Fatal(r)
	case <-time.After(time.Second):
		t.Fatal("lookup did not start")
	}
	duplicate := make(chan v1.ToolResult, 1)
	s.toolLookup(lookup{q.ctx, history, duplicate})
	if r := <-duplicate; r.Status != "duplicate_or_limit" {
		t.Fatal(r)
	}
	if id, tool := q.progressTool(); id != "history" || tool == nil || tool.Operation != "channel" || tool.Subject != "our discussion" {
		t.Fatal(id, tool)
	}
	input(":Kai!u@host PRIVMSG #two :Lolo what time is it?")
	if len(s.ai.active) != 2 {
		t.Fatal("other channel blocked during history read")
	}
	if _, err := g.DB.Exec("INSERT OR REPLACE INTO users VALUES(?,?,'ignored')", g.DB.Network, q.mask); err != nil {
		t.Fatal(err)
	}
	close(release)
	select {
	case done := <-s.historyFinished:
		s.finishHistory(done)
	case <-time.After(time.Second):
		t.Fatal("lookup did not finish")
	}
	r := <-reply
	if _, tool := q.progressTool(); tool != nil {
		t.Fatal("archive lookup is still marked active")
	}
	if r.Status != "request_unavailable" || r.Data != nil || len(q.recalled) != 0 {
		t.Fatal(r, q.recalled)
	}
}

func TestArchiveCancellationQueueAndShutdown(t *testing.T) {
	s := newSession(fixture(t), &wire{}, "test")
	sessionCtx, stopSession := context.WithCancel(t.Context())
	defer func() { stopSession(); s.historyWG.Wait() }()
	s.ai = newAI(sessionCtx)
	q := &question{key: "#room", nick: "Reader", mask: "reader!u@host", ctx: sessionCtx, room: &channelInfo{}, started: time.Now(), request: v1.Request{ID: "ask", Channel: "#room", Tools: true}}
	s.members[q.key] = map[string]string{"reader": q.mask}
	s.info[q.key] = q.room
	s.ai.active[q.request.ID] = q
	s.advertiseTools(q)
	started := make(chan string, 3)
	release := make(chan struct{}, 1)
	s.readArchive = func(ctx context.Context, query state.MemoryQuery) (state.MemoryPage, error) {
		started <- query.Topic
		select {
		case <-ctx.Done():
			return state.MemoryPage{}, ctx.Err()
		case <-release:
			return state.MemoryPage{Total: 1, Matches: []v1.Line{{Text: "result"}}}, nil
		}
	}
	query := func(ctx context.Context, topic string) chan v1.ToolResult {
		reply := make(chan v1.ToolResult, 1)
		s.startHistory(toolJob{lookup: lookup{ctx: ctx, reply: reply, call: v1.ToolCall{Name: toolspec.History.Name}}, q: q, start: time.Now()}, map[string]string{"scope": "channel", "keywords": topic, "view": "newest"})
		return reply
	}
	firstCtx, cancelFirst := context.WithCancel(sessionCtx)
	defer cancelFirst()
	first := query(firstCtx, "first")
	if got := <-started; got != "first" {
		t.Fatal(got)
	}
	second := query(sessionCtx, "second")
	if len(started) != 0 {
		t.Fatal("later query started before the first completed")
	}
	cancelFirst()
	s.finishHistory(<-s.historyFinished)
	if r := <-first; r.Status != "request_unavailable" || r.Data != nil {
		t.Fatal(r)
	}
	if got := <-started; got != "second" {
		t.Fatal(got)
	}
	release <- struct{}{}
	s.finishHistory(<-s.historyFinished)
	if r := <-second; r.Status != "ok" || r.Count != 1 {
		t.Fatal(r)
	}
	query(sessionCtx, "last")
	<-started
	stopSession()
	done := make(chan struct{})
	go func() { s.historyWG.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("archive reader survived session shutdown")
	}
}
