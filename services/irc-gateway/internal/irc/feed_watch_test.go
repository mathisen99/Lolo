package irc

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/feedwatch"
	"lolo.local/irc-gateway/internal/state"
	"lolo.local/irc-gateway/internal/workerclient"
)

type scriptedFeed struct {
	workerclient.Worker
	lists          map[string]v1.FeedSnapshot
	lastFetch      v1.FeedFetch
	fetches, calls int
}

func (f *scriptedFeed) FetchFeed(_ context.Context, q v1.FeedFetch) (v1.FeedSnapshot, error) {
	f.fetches++
	f.lastFetch = q
	snap := f.lists[q.Source]
	if len(snap.Items) > q.Limit {
		snap.Items = snap.Items[:q.Limit]
	}
	return snap, nil
}
func (f *scriptedFeed) ClassifyFeed(_ context.Context, b v1.FeedBatch) (v1.FeedVerdict, error) {
	f.calls++
	r := v1.FeedVerdict{Usage: v1.TokenMeter{Model: "gpt-6-luna", Input: 90, Output: 9}}
	for _, c := range b.Candidates {
		d := v1.FeedDecision{Match: !strings.Contains(c.Title, "unrelated")}
		for i, n := range c.Nearby {
			if strings.Contains(c.Title, "second publisher") && strings.Contains(n, "Atlas launch") {
				d.Same = i + 1
				break
			}
		}
		r.Decisions = append(r.Decisions, d)
	}
	return r, nil
}
func feedArgs(op, id string) map[string]string {
	a := map[string]string{}
	for k := range toolspec.FeedWatches.Fields {
		a[k] = ""
	}
	a["action"], a["id"] = op, id
	return a
}
func TestNewsWatchFromChannelThroughRankChangesAndRestart(t *testing.T) {
	ctx := t.Context()
	g := fixture(t)
	source := v1.HackerNewsTop
	items := []v1.FeedItem{}
	for i := 1; i <= 11; i++ {
		items = append(items, v1.FeedItem{ID: fmt.Sprint(i), Title: fmt.Sprintf("Ordinary article %d", i), URL: fmt.Sprintf("https://example.org/%d", i), Position: i})
	}
	items[0].Title = "LLM on the list at setup"
	items[0].Score = 30
	items[10].Title = "Atlas launch introduces new inference engine"
	items[10].Score = 30
	f := &scriptedFeed{lists: map[string]v1.FeedSnapshot{source: {Name: "Ranked News", Items: items, ETag: "ranked-ids", Modified: "list-time"}}}
	g.Worker = f
	s := newSession(g, &wire{outgoing: make(chan string, 24), aiOut: make(chan aiPacket, 1)}, "news")
	s.ready = true
	for _, room := range []string{"#admin", "#news", "#other"} {
		for _, nick := range []string{"Lolo", "Mod", "Reader"} {
			if e := s.handle(girc.ParseEvent(":" + nick + "!u@host JOIN " + room)); e != nil {
				t.Fatal(e)
			}
		}
	}
	if _, e := g.DB.Exec("INSERT OR REPLACE INTO users VALUES(?,?,'admin')", g.DB.Network, "mod!u@host"); e != nil {
		t.Fatal(e)
	}
	choice := func(nick string, a map[string]string) v1.ToolResult {
		return modelChoice(t, s, "#admin", nick+"!u@host", toolspec.FeedWatches.Name, a)
	}
	a := feedArgs("create", "")
	a["source"] = source
	a["topic"] = "language models"
	a["terms"] = "llm"
	a["hints"] = "inference"
	a["order"] = "ranked"
	a["channel"] = "#news"
	if r := choice("reader", a); r.Status != "not_permitted" || f.fetches != 0 {
		t.Fatal("normal created watch", r)
	}
	if r := modelChoice(t, s, "#admin", "reader!u@host", toolspec.ReadFeed.Name, map[string]string{"source": source, "limit": "3"}); r.Status != "ok" || r.Count != 3 || len(r.ResourceURLs) != 3 || r.ResourceURLs[0] != items[0].URL || len(r.SourceURLs) != 0 {
		t.Fatal("one-off feed", r)
	}
	a["source"] = "https://example.org/latest.xml"
	f.lists[a["source"]] = v1.FeedSnapshot{Name: "Latest updates"}
	if r := choice("mod", a); r.Status != "ranking_unverified" {
		t.Fatal("ordinary feed labeled ranked", r)
	}
	a["source"] = source
	r := choice("mod", a)
	if r.Status != "ok" {
		t.Fatal(r)
	}
	id := fmt.Sprint(r.Data.(state.FeedWatch).ID)
	a["channel"] = "#other"
	if r := choice("mod", a); r.Status != "ok" {
		t.Fatal(r)
	}
	p := feedwatch.Poller{DB: g.DB, Worker: f, Input: 20000, Output: 2000}
	now := time.Now()
	poll := func() {
		t.Helper()
		now = now.Add(6 * time.Minute)
		if e := p.Poll(ctx, now); e != nil {
			t.Fatal(e)
		}
	}
	lines := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		for range 5 {
			if e := s.deliverFeed(ctx); e != nil {
				t.Fatal(e)
			}
			select {
			case pkt := <-s.w.aiOut:
				claimed, e := pkt.before()
				if e != nil || !claimed {
					t.Fatal("claim", claimed, e)
				}
				if e = pkt.written(); e != nil {
					t.Fatal(e)
				}
				room := strings.Fields(pkt.line)[1]
				if _, ok := out[room]; ok {
					t.Fatal("repeat in channel", room)
				}
				out[room] = pkt.line
			default:
				return out
			}
		}
		return out
	}
	before := f.fetches
	poll()
	if f.fetches != before+1 || len(lines()) != 0 || f.calls != 0 {
		t.Fatal("quiet shared baseline")
	}
	// Quiet and nonmatching observations are searchable only in the rooms that saw them.
	for {
		imported, err := g.DB.ImportNews(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !imported {
			break
		}
	}
	for room, want := range map[string]int{"#admin": 3, "#news": 10, "#other": 10} {
		var n int
		if e := g.DB.QueryRow("SELECT count(*) FROM news_items WHERE room=?", room).Scan(&n); e != nil || n != want {
			t.Fatalf("%s archive=%d want %d: %v", room, n, want, e)
		}
	}
	items[8], items[10] = items[10], items[8]
	items[8].Position, items[10].Position = 9, 11
	for _, score := range []int{7, 29} {
		items[8].Score = score
		poll()
		if got := lines(); len(got) != 0 || f.calls != 0 {
			t.Fatal("below-threshold story triggered an alert or classification", score, got, f.calls)
		}
		if q := f.lastFetch; q.ETag != "" || q.Modified != "" || len(q.Known) != 0 {
			t.Fatal("HN watch reused cached ranks or scores", q)
		}
	}
	items[8].Score = 30
	poll()
	if f.calls != 1 {
		t.Fatal("shared classification", f.calls)
	}
	s.upstream.state = "disconnected"
	if len(lines()) != 0 {
		t.Fatal("delivered offline")
	}
	s.upstream.state = ""
	got := lines()
	for _, room := range []string{"#news", "#other"} {
		want := "PRIVMSG " + room + " :\x02HN #9\x02 at " + now.UTC().Format("15:04 UTC") + " · Atlas launch introduces new inference engine | Article https://example.org/11 | Comments https://news.ycombinator.com/item?id=11"
		if got[room] != want {
			t.Fatal(got)
		}
	}
	// Reopen persistent state in a new poller, then drop and re-enter the top ten.
	db, e := state.Open(g.DB.Dir, g.DB.Network, "again", "#test-room")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	g.DB = db
	p.DB = db
	items[8], items[10] = items[10], items[8]
	items[8].Position, items[10].Position = 9, 11
	poll()
	items[8], items[10] = items[10], items[8]
	items[8].Position, items[10].Position = 9, 11
	poll()
	poll()
	if got := lines(); len(got) != 0 || f.calls != 1 {
		t.Fatal("replayed after restart", got, f.calls)
	}
	if r := choice("mod", feedArgs("pause", id)); r.Status != "ok" {
		t.Fatal(r)
	}
	if r := choice("mod", feedArgs("resume", id)); r.Status != "ok" {
		t.Fatal(r)
	}
	items[1].Title = "LLM benchmark results"
	items[1].Score = 7
	poll()
	if got := lines(); len(got) != 0 {
		t.Fatal("low-score story at resume", got)
	}
	items[1].Score = 30
	poll()
	if got := lines(); len(got) != 2 || !strings.Contains(got["#news"], items[1].Title) {
		t.Fatal("story crossing the threshold after a quiet baseline", got)
	}
	if r := choice("mod", feedArgs("inspect", id)); r.Status != "ok" || r.Data.(state.FeedWatch).LastAlert == 0 {
		t.Fatal(r)
	}
	if r := choice("mod", feedArgs("remove", id)); r.Status != "ok" {
		t.Fatal(r)
	}
	if r := choice("mod", feedArgs("list", "")); r.Count != 1 {
		t.Fatal(r)
	}
}

func TestFeedBudgetEventDedupAndRecovery(t *testing.T) {
	g := fixture(t)
	db := g.DB
	ctx := t.Context()
	now := time.Now().UTC().Truncate(24 * time.Hour).Add(time.Hour)
	owner := "mod!u@host"
	if _, e := db.Exec("INSERT INTO users VALUES(?,?,'admin')", db.Network, owner); e != nil {
		t.Fatal(e)
	}
	f := &scriptedFeed{lists: map[string]v1.FeedSnapshot{}}
	p := feedwatch.Poller{DB: db, Worker: f, Input: 20000, Output: 2000}
	w := state.FeedWatch{Room: "#news", Topic: "computing", Terms: "llm", Hints: "inference", Owner: owner, Cutoff: 10}
	set := func(source, id, title string) {
		f.lists[source] = v1.FeedSnapshot{Name: "Reports", Items: []v1.FeedItem{{ID: id, Title: title, URL: "https://example.org/" + id, Position: 1}}}
	}
	for _, source := range []string{"a", "b"} {
		w.Source = source
		if _, e := db.SaveFeedWatch(ctx, w, v1.FeedSnapshot{Name: "Reports"}, true, now); e != nil {
			t.Fatal(e)
		}
	}
	poll := func() {
		t.Helper()
		now = now.Add(6 * time.Minute)
		if e := p.Poll(ctx, now); e != nil {
			t.Fatal(e)
		}
	}
	get := func() []state.FeedNotice {
		t.Helper()
		out, e := db.FeedNotices([]string{"#news"}, now)
		if e != nil {
			t.Fatal(e)
		}
		return out
	}
	set("a", "original", "Atlas launch of LLM Vega")
	set("b", "syndicated", "Vega LLM Atlas release from second publisher")
	poll()
	if len(get()) != 2 || get()[0].Event != get()[1].Event || f.calls != 1 {
		t.Fatal(get(), f.calls)
	}
	n := get()[0]
	ok, e := db.ClaimFeed(n, now)
	if e != nil || !ok || len(get()) != 0 {
		t.Fatal("uncertain receipt", ok, e, get())
	}
	// A known zero-byte failure permits another attempt. The second ambiguous
	// receipt survives startup and suppresses both publishers.
	if e := db.ReleaseFeed(n); e != nil || len(get()) != 2 {
		t.Fatal(e, get())
	}
	if ok, e = db.ClaimFeed(n, now); e != nil || !ok {
		t.Fatal(ok, e)
	}
	again, e := state.Open(db.Dir, db.Network, "restart", "#test-room")
	if e != nil {
		t.Fatal(e)
	}
	defer again.Close()
	db = again
	p.DB = db
	if len(get()) != 0 {
		t.Fatal("uncertain write replayed")
	}
	set("b", "recall", "Atlas recalls Vega LLM after reliability problems")
	poll()
	if len(get()) != 1 || get()[0].Event == n.Event {
		t.Fatal("new development lost", get())
	}
	previous := f.calls
	p.Input, p.Output = 0, 0
	set("a", "maybe", "A different inference architecture")
	set("b", "clear", "LLM training data published")
	poll()
	if f.calls != previous || len(get()) != 1 || get()[0].Item.ID != "clear" {
		t.Fatal("budget", f.calls, get())
	}
	ws, e := db.FeedWatches(ctx, "a", 0)
	if e != nil || ws[0].Status != "budget_deferred" {
		t.Fatal(ws, e)
	}
	f.lists["b"] = v1.FeedSnapshot{Failure: "invalid_feed", RetryAfter: 3600}
	poll()
	if len(get()) != 0 {
		t.Fatal("stale notice from failed source")
	}
	ws, e = db.FeedWatches(ctx, "b", 0)
	if e != nil || ws[0].Error != "invalid_feed" {
		t.Fatal(ws, e)
	}
	now = now.Add(24 * time.Hour)
	p.Input, p.Output = 20000, 2000
	poll()
	if f.calls != previous+1 || len(get()) != 1 || get()[0].Item.ID != "maybe" {
		t.Fatal(get(), f.calls)
	}
	var metered int
	if e := db.QueryRow("SELECT count(*) FROM billing_calls WHERE kind='openai.feed_classification' AND input=90 AND output=9").Scan(&metered); e != nil || metered != f.calls {
		t.Fatal("billing", metered, e)
	}
}

func TestFeedNoticeThroughIRCWriter(t *testing.T) {
	now := time.Now()
	article := "https://simonwillison.net/2026/Nov/28/code-driven-ai-illustrations/"
	title := "Code-driven AI illustrations are more useful than images from image models"
	for _, tc := range []struct {
		name, source, want string
		item               v1.FeedItem
	}{
		{"RSS", "https://example.org/feed", "[News] Test story https://example.org/report",
			v1.FeedItem{ID: "10", URL: "https://example.org/report", Title: "Test story", Position: 1}},
		{"HN", v1.HackerNewsTop, "\x02HN #9\x02 at " + now.UTC().Format("15:04 UTC") + " · " + title + " | Article " + article + " | Comments https://news.ycombinator.com/item?id=50724017",
			v1.FeedItem{ID: "50724017", URL: article, Title: title, Position: 9, Score: 30}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := fixture(t)
			ctx := t.Context()
			const mask = "mod!u@host"
			if _, err := g.DB.Exec("INSERT INTO users VALUES(?,?,'admin')", g.DB.Network, mask); err != nil {
				t.Fatal(err)
			}
			snap := v1.FeedSnapshot{Name: "News", Items: []v1.FeedItem{tc.item}}
			w := state.FeedWatch{Source: tc.source, Ranked: tc.source == v1.HackerNewsTop, Room: "#test-room", Cutoff: 10, Owner: mask}
			if _, err := g.DB.SaveFeedWatch(ctx, w, snap, true, now); err != nil {
				t.Fatal(err)
			}
			p := feedwatch.Poller{DB: g.DB, Worker: &scriptedFeed{lists: map[string]v1.FeedSnapshot{w.Source: snap}}}
			if err := p.Poll(ctx, now); err != nil {
				t.Fatal(err)
			}
			l := connect(t, g)
			l.send(t, ":net 001 Lolo :welcome")
			l.read(t)
			l.send(t, ":Lolo!u@host JOIN #test-room")
			l.read(t)
			l.read(t)
			if line := l.read(t); line != "PRIVMSG #test-room :"+tc.want {
				t.Fatal(line)
			}
			l.cancel()
			l.read(t)
			if err := l.end(t); err != nil {
				t.Fatal(err)
			}
			var status string
			if err := g.DB.QueryRow("SELECT state FROM feed_delivery WHERE network=? AND room='#test-room'", g.DB.Network).Scan(&status); err != nil || status != "sent" {
				t.Fatal(status, err)
			}

			if err := g.Journal.Flush(ctx); err != nil {
				t.Fatal(err)
			}
			var summary string
			if err := g.DB.QueryRow("SELECT summary FROM events WHERE channel='#test-room' AND name='feed.sent'").Scan(&summary); err != nil {
				t.Fatal(err)
			}
			want := "Wrote news alert for watch 1"
			if tc.source == v1.HackerNewsTop {
				want += " (HN item 50724017, #9 at " + now.UTC().Format(time.RFC3339) + ")"
			}
			if summary != want {
				t.Fatalf("delivery evidence %q, want %q", summary, want)
			}
		})
	}
}

func TestHNNoticeKeepsDiscussionWithinWireBudget(t *testing.T) {
	const thread = "https://news.ycombinator.com/item?id=17"
	n := state.FeedNotice{Source: v1.HackerNewsTop, Room: "#news", Name: "Hacker News", Checked: 1}
	n.Item = v1.FeedItem{ID: "17", Position: 2, URL: thread, Title: "Ask HN: a text post"}
	if got := noticeLine(n, 390); strings.Count(got, thread) != 1 || strings.Contains(got, " | Article ") || !strings.HasSuffix(got, " | Comments "+thread) {
		t.Fatal(got)
	}
	n.Item.Title = strings.Repeat("世", 200)
	n.Item.URL = "https://example.org/" + strings.Repeat("q", 450)
	const budget = 160
	line := noticeLine(n, budget)
	if len(line)-len("PRIVMSG #news :") > budget || !utf8.ValidString(line) || !strings.HasSuffix(line, "… | Comments "+thread) || strings.Contains(line, "example.org") {
		t.Fatal(line)
	}
	if noticeLine(n, 20) != "" {
		t.Fatal("sent a partial link")
	}
	n.Item.ID = "17&other=1"
	if noticeLine(n, 390) != "" {
		t.Fatal("accepted malformed submission ID")
	}
	n.Item.ID = "17"
	n.Item.Title = "invalid\x02 title"
	if noticeLine(n, 390) != "" {
		t.Fatal("accepted formatting supplied by a feed")
	}
}

func TestPendingHNNoticeFromOlderGatewayNeedsScore(t *testing.T) {
	db := fixture(t).DB
	ctx := t.Context()
	now := time.Now()
	w := state.FeedWatch{Source: v1.HackerNewsTop, Room: "#news", Cutoff: 20}
	item := v1.FeedItem{ID: "17", Title: "Queued story", URL: "https://example.org/17", Position: 6}
	snap := v1.FeedSnapshot{Name: "Hacker News", Items: []v1.FeedItem{item}}
	id, err := db.SaveFeedWatch(ctx, w, snap, true, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.FeedFetched(state.FeedSource{Source: w.Source, Limit: w.Cutoff}, snap, now, now.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	w.ID, w.Revision = id, 1
	legacy := state.FeedAlert{Event: "legacy", Item: item}
	if err := db.ReplaceFeedQueue(w, "[]", []state.FeedAlert{legacy}, "watching", now); err != nil {
		t.Fatal(err)
	}
	if got, err := db.FeedNotices([]string{w.Room}, now); err != nil || len(got) != 0 {
		t.Fatal("listed legacy notice without a score", got, err)
	}
	if claimed, err := db.ClaimFeed(state.FeedNotice{Watch: id, Revision: w.Revision, FeedAlert: legacy}, now); err != nil || claimed {
		t.Fatal("claimed legacy notice without a score", claimed, err)
	}
}
