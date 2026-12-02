package irc

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

const oldClose = "market close: GSPC 7345.91 | NVDA 152.49 | ARM 171.4 | AMD 427.885 | NET 331.08 | DDOG 170.855 | TSLA 413.785 | SPCX 137.83 | ANT 106.178"
const newClose = "market close: GSPC 7405.35 | NVDA 156.725 | ARM 179.485 | AMD 463.79 | NET 332.53 | DDOG 184.87 | TSLA 424.46 | SPCX 137.5 | ANT 110.64"
const testMarketMask = "stylometer!fixture@example.invalid"

func marketSession(t *testing.T, g *Gateway) *session {
	t.Helper()
	s := newSession(g, &wire{outgoing: make(chan string, 256)}, "fixture")
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	s.ai = newAI(ctx)
	s.ready = true
	for _, room := range []string{"#robots", "#other"} {
		if err := s.handle(girc.ParseEvent(":Lolo!test@local JOIN " + room)); err != nil {
			t.Fatal(err)
		}
	}
	for len(s.w.outgoing) > 0 {
		<-s.w.outgoing
	}
	return s
}

func diskMarket(t *testing.T) *Gateway {
	t.Helper()
	g := fixture(t)
	dir := t.TempDir()
	db, err := state.Open(dir, "irc.rizon.net", "fixture", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	g.DB = db
	t.Cleanup(func() { g.DB.Close() })
	g.Config.MarketPerson = db.MemoryPerson("#robots", testMarketMask)
	return g
}

func marketFeed(t *testing.T, s *session, raw string) []string {
	t.Helper()
	e := girc.ParseEvent(raw)
	if e == nil {
		t.Fatal("invalid fixture IRC message")
	}
	if err := s.handle(e); err != nil {
		t.Fatal(err)
	}
	var lines []string
	for len(s.w.outgoing) > 0 {
		line := <-s.w.outgoing
		if strings.HasPrefix(line, "PRIVMSG ") {
			lines = append(lines, line)
		}
	}
	return lines
}

func saveMarket(t *testing.T, g *Gateway, mask, room, id, text string, at time.Time) {
	t.Helper()
	line := v1.Line{Speaker: "stylometer", Person: g.DB.MemoryPerson(room, mask), Text: text, MessageID: id}
	if err := g.DB.Remember(room, "stylometer", "", at, line); err != nil {
		t.Fatal(err)
	}
}

func TestMarketRegularCloseAndAfterhoursThroughChannelIngress(t *testing.T) {
	g := diskMarket(t)
	now := time.Now().In(marketZone)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, marketZone)
	prev := today.AddDate(0, 0, -1).Add(16 * time.Hour)
	saveMarket(t, g, testMarketMask, "#robots", "old", oldClose, prev)
	saveMarket(t, g, "stylometer!other@example.invalid", "#robots", "spoof", "market close: AMD 1", prev.Add(time.Minute))
	saveMarket(t, g, testMarketMask, "#other", "other", "market close: AMD 1", prev.Add(2*time.Minute))
	s := marketSession(t, g)
	lines := marketFeed(t, s, ":"+testMarketMask+" PRIVMSG #robots :"+newClose)
	if len(lines) != 1 {
		t.Fatal(lines)
	}
	for _, v := range []string{"PRIVMSG #robots :\x02stylometer moves\x02", prev.Format(time.DateOnly), "8 up / 1 down", "\x0303▲8.39%\x0f", "\x0304▼0.24%\x0f"} {
		if !strings.Contains(lines[0], v) {
			t.Fatalf("missing %q in %q", v, lines[0])
		}
	}
	if strings.Contains(lines[0], "AMD") || strings.Contains(lines[0], "463.79") {
		t.Fatal(lines)
	}
	// Reopen the persisted DB to exercise the first live input after reconnect.
	dir := g.DB.Dir
	g.DB.Close()
	var err error
	g.DB, err = state.Open(dir, "irc.rizon.net", "next", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	s = marketSession(t, g)
	if out := marketFeed(t, s, ":"+testMarketMask+" PRIVMSG #robots :"+newClose); len(out) != 0 {
		t.Fatal("replayed close", out)
	}
	after := marketFeed(t, s, ":"+testMarketMask+" PRIVMSG #robots :afterhours mid: AMD 464.79 | SPCX 137.5 | NEW 1")
	joined := strings.Join(after, " ")
	for _, v := range []string{today.Format(time.DateOnly), "▲0.22%", "→0.00%", "?close"} {
		if !strings.Contains(joined, v) {
			t.Fatal(joined)
		}
	}
	var n int
	if err = g.DB.QueryRow("SELECT count(*) FROM billing_requests").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if len(s.ai.active) != 0 || len(s.ai.queue) != 0 {
		t.Fatal("bulletin started a question")
	}
}

func TestMarketPinScopePlaybackAndSwitch(t *testing.T) {
	t.Setenv("LOLO_RIZON_STYLOMETER_PERSON", strings.Repeat("a", 24))
	t.Setenv("LOLO_RIZON_MARKET_RECAP", "false")
	c, e := ConfigFromEnv()
	if e != nil || !c.MarketDisabled {
		t.Fatal(e)
	}
	if err := os.Unsetenv("LOLO_RIZON_MARKET_RECAP"); err != nil {
		t.Fatal(err)
	}
	c, e = ConfigFromEnv()
	if e != nil || c.MarketDisabled {
		t.Fatal("default", e)
	}
	t.Setenv("LOLO_RIZON_MARKET_RECAP", "true")
	c, e = ConfigFromEnv()
	if e != nil || c.MarketDisabled {
		t.Fatal("explicit on", e)
	}
	t.Setenv("LOLO_RIZON_MARKET_RECAP", "mistyped")
	if _, err := ConfigFromEnv(); err == nil {
		t.Fatal("invalid switch")
	}
	g := diskMarket(t)
	s := marketSession(t, g)
	for _, raw := range []string{":stylometer!other@example.invalid PRIVMSG #robots :market mid: A 3", ":" + testMarketMask + " PRIVMSG #other :market mid: A 3", ":Lolo!test@local PRIVMSG #robots :market mid: A 3", ":" + testMarketMask + " PRIVMSG #robots :market mid: A unknown", ":server BATCH +back znc.in/playback", "@batch=back :" + testMarketMask + " PRIVMSG #robots :market mid: A 3", ":server BATCH -back", fmt.Sprintf("@time=%s :%s PRIVMSG #robots :market mid: A 4", time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano), testMarketMask)} {
		if out := marketFeed(t, s, raw); len(out) > 0 {
			t.Fatal(out)
		}
	}
	for i, mode := range []string{"disabled", "other network", "no pin", "wrong bouncer", "other advertised network"} {
		pin := g.Config.MarketPerson
		g.Config.MarketDisabled = mode == "disabled"
		if mode == "other network" {
			g.DB.Network = "irc.libera.chat"
		}
		if mode == "no pin" {
			g.Config.MarketPerson = ""
		}
		if mode == "wrong bouncer" {
			g.Config.Bouncer = &Bouncer{Username: "fixture/libera"}
		}
		if mode == "other advertised network" {
			s.networkName = "Libera"
		}
		if out := marketFeed(t, s, fmt.Sprintf(":%s PRIVMSG #robots :market mid: A %d", testMarketMask, 10+i)); len(out) > 0 {
			t.Fatal(mode, out)
		}
		g.Config.MarketDisabled = false
		g.DB.Network = "irc.rizon.net"
		g.Config.MarketPerson = pin
		g.Config.Bouncer = nil
		s.networkName = ""
	}
	if out := marketFeed(t, s, "@msgid=id1 :"+testMarketMask+" PRIVMSG #robots :premarket open: BTC 100"); len(out) == 0 {
		t.Fatal("expected current bulletin")
	}
	s = marketSession(t, g)
	if out := marketFeed(t, s, "@msgid=id1 :"+testMarketMask+" PRIVMSG #robots :premarket mid: BTC 102"); len(out) != 0 {
		t.Fatal("replayed message ID", out)
	}
	if out := marketFeed(t, s, ":"+testMarketMask+" PRIVMSG #robots :premarket mid: BTC 100"); len(out) == 0 {
		t.Fatal("new session with identical quotes")
	}
}

func TestMarketOlderClosesAndFreshTradingDay(t *testing.T) {
	g := diskMarket(t)
	s := marketSession(t, g)
	now := time.Now().In(marketZone)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, marketZone)
	older := day.AddDate(0, 0, -4)
	previous := day.AddDate(0, 0, -1)
	saveMarket(t, g, testMarketMask, "#robots", "older", "market close: NEW 1 | AMD 421", older)
	saveMarket(t, g, testMarketMask, "#robots", "close", "market close: AMD 450", previous)
	body := "market open: NEW 2 | AMD 450"
	saveMarket(t, g, testMarketMask, "#robots", "yesterday", body, previous.Add(time.Hour))
	got := strings.Join(marketFeed(t, s, ":"+testMarketMask+" PRIVMSG #robots :"+body), " ")
	if !strings.Contains(got, "@"+older.Format(time.DateOnly)) || !strings.Contains(got, "regular close "+previous.Format(time.DateOnly)) || !strings.Contains(got, "▲100.00%") {
		t.Fatal(got)
	}
	if got := marketFeed(t, s, ":"+testMarketMask+" PRIVMSG #robots :market open: NEW 2 | AMD 451"); len(got) != 0 {
		t.Fatal("flood guard", got)
	}
}

func TestMarketSourceMentionStillReachesParticipationRouting(t *testing.T) {
	g := diskMarket(t)
	worker := &testWorker{calls: make(chan modelCall, 1)}
	g.Worker = worker
	g.toolRequests = make(chan lookup)
	s := marketSession(t, g)
	body := "Lolo, how do you compare the latest market close?"
	if lines := marketFeed(t, s, ":"+testMarketMask+" PRIVMSG #robots :"+body); len(lines) != 0 {
		t.Fatal(lines)
	}
	select {
	case call := <-worker.calls:
		if !call.q.Participation || call.q.Ask.Text != body || call.q.Channel != "#robots" {
			t.Fatal(call.q.Ask)
		}
		call.answer <- v1.Reply{Silent: true}
		select {
		case done := <-s.ai.events:
			s.completeAI(done)
		case <-time.After(3 * time.Second):
			t.Fatal("no participation result")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ordinary mention did not reach worker")
	}
	if len(s.ai.active) != 0 || len(s.w.outgoing) != 0 {
		t.Fatal("silence did not end the turn")
	}
}
