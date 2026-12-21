package irc

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/feedwatch"
	"lolo.local/irc-gateway/internal/state"
)

func TestSocialWatchFromAccountSetupToTopicAlerts(t *testing.T) {
	g := fixture(t)
	const nick = "mod!u@host"
	const source = "x:id:123"
	now := time.Now()
	item := func(id, title string, when time.Time, rank int) v1.FeedItem {
		return v1.FeedItem{ID: id, Title: title, URL: "https://x.com/fixture/status/" + id, Published: when.Unix(), Position: rank}
	}
	base := v1.FeedSnapshot{Name: "X @fixture", AccountSource: source, Items: []v1.FeedItem{item("111", "The server is starting over", now.Add(-time.Hour), 1)}}
	f := &scriptedFeed{lists: map[string]v1.FeedSnapshot{"x:fixture": base, source: base}}
	g.Worker = f
	s := newSession(g, &wire{outgoing: make(chan string, 20), aiOut: make(chan aiPacket, 1)}, "social")
	s.ready = true
	for _, room := range []string{"#news", "#else"} {
		for _, name := range []string{"Lolo", "mod", "reader"} {
			if e := s.handle(girc.ParseEvent(":" + name + "!u@host JOIN " + room)); e != nil {
				t.Fatal(e)
			}
		}
	}
	if _, e := g.DB.Exec("INSERT OR REPLACE INTO users VALUES(?,?,'admin')", g.DB.Network, nick); e != nil {
		t.Fatal(e)
	}
	a := feedArgs("create", "")
	a["source"] = "x:@Fixture"
	a["order"] = "feed"
	a["topic"] = "updates about resets"
	a["terms"] = "reset, resets, starts over"
	a["hints"] = "maintenance"
	call := func(n string, args map[string]string) v1.ToolResult {
		return modelChoice(t, s, "#news", n, toolspec.FeedWatches.Name, args)
	}
	if got := call("reader!u@host", a); got.Status != "not_permitted" || f.fetches != 0 {
		t.Fatal(got)
	}
	if got := modelChoice(t, s, "#news", "reader!u@host", toolspec.ReadFeed.Name, map[string]string{"source": "x:fixture", "limit": "1"}); got.Status != "invalid_arguments" || f.fetches != 0 {
		t.Fatal(got)
	}
	f.lists["x:fixture"] = v1.FeedSnapshot{Failure: "social_rate_limited"}
	if got := call(nick, a); got.Status != "social_rate_limited" {
		t.Fatal(got)
	}
	f.lists["x:fixture"] = v1.FeedSnapshot{Name: "Legacy snapshot"}
	if got := call(nick, a); got.Status != "social_account_unavailable" {
		t.Fatal("unconfirmed author", got)
	}
	f.lists["x:fixture"] = base
	res := call(nick, a)
	if res.Status != "ok" {
		t.Fatal(res)
	}
	w := res.Data.(state.FeedWatch)
	if w.Source != source || w.Room != "#news" || w.Cutoff != 50 || w.SourceName != base.Name {
		t.Fatal(w)
	}
	p := feedwatch.Poller{DB: g.DB, Worker: f, Input: 20000, Output: 2000}
	poll := func() {
		t.Helper()
		now = now.Add(6 * time.Minute)
		if e := p.Poll(t.Context(), now); e != nil {
			t.Fatal(e)
		}
	}
	notices := func() []state.FeedNotice {
		t.Helper()
		n, e := g.DB.FeedNotices([]string{"#news", "#else"}, now)
		if e != nil {
			t.Fatal(e)
		}
		return n
	}
	poll()
	if n := notices(); len(n) != 0 || f.calls != 0 {
		t.Fatal("quiet baseline", n, f.calls)
	}
	lastSuccess := now.UnixMilli()
	id := fmt.Sprint(w.ID)
	inspect := func() state.FeedWatch {
		t.Helper()
		result := call(nick, feedArgs("inspect", id))
		if result.Status != "ok" {
			t.Fatal(result)
		}
		return result.Data.(state.FeedWatch)
	}
	now = now.Add(5 * time.Minute)
	for i, minutes := range []int{5, 10, 15, 15, 60} {
		failed := v1.FeedSnapshot{Failure: "social_account_unavailable"}
		if minutes == 60 {
			failed = v1.FeedSnapshot{Failure: "social_rate_limited", RetryAfter: 3600}
		}
		f.lists[source] = failed
		if e := p.Poll(t.Context(), now); e != nil {
			t.Fatal(e)
		}
		got := inspect()
		next := now.Add(time.Duration(minutes) * time.Minute)
		if got.Checked != lastSuccess || got.LastAttempt != now.UnixMilli() || got.NextCheck != next.UnixMilli() || got.Failures != i+1 || got.Error != failed.Failure || len(notices()) != 0 {
			t.Fatal("wrong watch health", got)
		}
		before := f.fetches
		if e := p.Poll(t.Context(), next.Add(-time.Millisecond)); e != nil || f.fetches != before {
			t.Fatal("polled before due", e)
		}
		now = next
	}
	snap := base
	snap.Items = []v1.FeedItem{item("115", "Everything starts over tonight", now, 1), item("114", "Maintenance timetable and presets", now, 2), item("113", "Everything starts over tonight", now, 3), item("100", "Old entry reappeared", now.Add(-24*time.Hour), 4)}
	f.lists[source] = snap
	p.Input = 0
	poll()
	if got := inspect(); got.Error != "" || got.Failures != 0 || got.Checked != now.UnixMilli() || got.LastAttempt != got.Checked || got.NextCheck != now.Add(5*time.Minute).UnixMilli() {
		t.Fatal("did not recover", got)
	}
	if n := notices(); len(n) != 2 || f.calls != 0 {
		t.Fatal("free matches with zero model budget", n)
	}
	p.Input = 20000
	poll()
	n := notices()
	if len(n) != 2 || n[0].Room != "#news" || n[1].Room != "#news" || f.calls != 0 {
		t.Fatal("saved alias and distinct-post matches", n, f.calls)
	}
	archived := func(room string, want int) {
		t.Helper()
		page, err := g.DB.Recall(t.Context(), state.MemoryQuery{
			Room: room, Person: "bot", Nick: "lolo", Topic: "starts over",
			Until: time.Now().Add(time.Second),
		})
		if err != nil || page.Total != want || len(page.Matches) != want {
			t.Fatal("wrong number of archived alerts", room, page, err)
		}
		for i, line := range page.Matches {
			id := []string{"115", "113"}[want-1-i]
			if line.Speaker != "Lolo" || line.MessageID == "" || line.Text != "X @fixture · Everything starts over tonight | https://x.com/fixture/status/"+id {
				t.Fatal("wrong archived alert", line)
			}
		}
	}
	for i, id := range []string{"115", "113"} {
		if e := s.deliverFeed(t.Context()); e != nil {
			t.Fatal(e)
		}
		select {
		case pkt := <-s.w.aiOut:
			if pkt.line != "PRIVMSG #news :\x02X @fixture\x02 · Everything starts over tonight | https://x.com/fixture/status/"+id {
				t.Fatal(pkt.line)
			}
			if ok, e := pkt.before(); e != nil || !ok {
				t.Fatal(ok, e)
			}
			archived("#news", i)
			if e := pkt.written(); e != nil {
				t.Fatal(e)
			}
			archived("#news", i+1)
			archived("#else", 0)
		default:
			t.Fatal("missing packet")
		}
	}
	reopened, err := state.Open(g.DB.Dir, g.DB.Network, "restart", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	g.DB = reopened
	p.DB = reopened
	poll()
	archived("#news", 2)
	if n := notices(); len(n) != 0 || f.calls != 0 {
		t.Fatal("duplicate on repeat", n, f.calls)
	}
	if got := call(nick, feedArgs("pause", id)); got.Status != "ok" {
		t.Fatal(got)
	}
	before := f.fetches
	poll()
	if f.fetches != before {
		t.Fatal("paused account fetched")
	}
	if got := call(nick, feedArgs("resume", id)); got.Status != "ok" {
		t.Fatal(got)
	}
	snap.Items = []v1.FeedItem{item("116", "Offline reset", now, 1)}
	f.lists[source] = snap
	poll()
	if n := notices(); len(n) != 0 || f.calls != 0 {
		t.Fatal("resume announced backlog", n)
	}
	if _, e := g.DB.Exec("DELETE FROM users WHERE network=? AND mask=?", g.DB.Network, nick); e != nil {
		t.Fatal(e)
	}
	before = f.fetches
	poll()
	if f.fetches != before {
		t.Fatal("revoked source still fetched")
	}
	var stored int
	if err := g.DB.QueryRow("SELECT (SELECT count(*) FROM news_inbox)+(SELECT count(*) FROM feed_articles)+(SELECT count(*) FROM billing_calls WHERE kind='openai.feed_classification')+(SELECT count(*) FROM feed_budget)").Scan(&stored); err != nil || stored != 0 {
		t.Fatal("social poll created news or billing state", stored, err)
	}
}

func TestSocialConfigurationOutcomesArePublicAndScoped(t *testing.T) {
	for _, v := range []string{"x_api_not_configured", "social_rate_limited", "x_api_access_denied", "social_account_unavailable"} {
		if v1.FeedFailure(v) != v {
			t.Fatal(v)
		}
	}
	if strings.Contains(v1.FeedFailure("private provider body"), "private") {
		t.Fatal("provider detail exposed")
	}
}
