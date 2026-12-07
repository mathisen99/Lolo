package trading

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"testing"
	"time"

	"lolo.local/irc-gateway/internal/state"
)

// Run explicitly with a market-data key. The only orders are in a temporary game database.
type measuredRequest func(*http.Request) (*http.Response, error)

func (f measuredRequest) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestLiveMarketRound(t *testing.T) {
	if os.Getenv("LOLO_LIVE_MARKETS") != "1" {
		t.Skip("opt-in market provider check")
	}
	key := os.Getenv("LIVECOINWATCH_API_KEY")
	if key == "" {
		t.Fatal("missing Live Coin Watch key")
	}
	db, e := state.Open(t.TempDir(), "market-test", "live-test", "#test")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	s := New(db, key)
	upstream := s.http.Transport
	s.http.Transport = measuredRequest(func(req *http.Request) (*http.Response, error) {
		start := time.Now()
		res, err := upstream.RoundTrip(req)
		status := 0
		if res != nil {
			status = res.StatusCode
		}
		t.Logf("%s %s HTTP %d in %v", req.URL.Host, req.URL.Path, status, time.Since(start))
		return res, err
	})
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Second)
	defer cancel()
	r := s.Lookup(ctx, map[string]string{"action": "compare", "assets": "BTC,ETH"})
	if r.Status != "ok" || r.Count != 2 {
		t.Fatalf("crypto comparison: %s", r.Status)
	}
	stock, e := s.stockQuote(ctx, instruments[3])
	if e != nil || stock.Price <= 0 {
		t.Fatalf("stock quote: %v", e)
	}
	t.Logf("%s %s %s at %s", stock.Asset, stock.Price, stock.Currency, stock.At)
	a := map[string]string{"action": "bet", "asset": "BTC", "side": "up", "stake": "50", "duration": "1m"}
	r, e = s.Trade(ctx, "#test", Player{Mask: "player", Nick: "Player"}, "first-bet", a, time.Now(), true)
	if e != nil || r.Status != "ok" || r.Data.(map[string]any)["new_player"] != true {
		t.Fatalf("first bet: %s %v", r.Status, e)
	}
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	defer func() { cancel(); <-done }()
	for {
		var it string
		e = db.QueryRow("SELECT detail FROM paper_orders WHERE active=0").Scan(&it)
		if e == nil {
			var status string
			e = db.QueryRow("SELECT json_extract(detail,'$.Status') FROM paper_orders WHERE active=0").Scan(&status)
			if e != nil || status == "trade_refunded" {
				t.Fatalf("live round did not price both boundaries: %s %v %s", status, e, it)
			}
			t.Log("live one-minute BTC round", status)
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("live round timed out")
		case <-time.After(time.Second):
		}
	}
}

// Exercise both playable durations against the public exchange in isolation.
func TestLiveQuickRounds(t *testing.T) {
	if os.Getenv("LOLO_LIVE_QUICK_ROUNDS") != "1" {
		t.Skip("opt-in public exchange test")
	}
	s := New(gameFixture(t).DB, "")
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Minute)
	defer cancel()
	start := time.Now()
	for _, a := range []map[string]string{
		{"action": "bet", "asset": "BTC", "side": "up", "stake": "100"},
		{"action": "bet", "asset": "ETH", "side": "down", "stake": "200", "duration": "5m"},
	} {
		r, err := s.Trade(ctx, "#test", Player{Mask: "player", Nick: "Player"}, a["asset"], a, start, true)
		if err != nil || r.Status != "ok" {
			t.Fatal("acceptance", a["asset"], r.Status, err)
		}
	}
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	defer func() { cancel(); <-done }()
	seen := map[string]bool{}
	for len(seen) < 2 {
		rows, err := s.DB.Query("SELECT detail FROM paper_orders WHERE active=0")
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var raw []byte
			if err = rows.Scan(&raw); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			var o Order
			if err = json.Unmarshal(raw, &o); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			if seen[o.Asset] {
				continue
			}
			if !slices.Contains([]string{"trade_won", "trade_lost", "trade_tied"}, o.Status) || o.Entry <= 0 || o.Exit <= 0 || o.QuoteVenue != krakenVenue || o.Closed.Sub(o.Opened) != o.Duration || o.EntryObserved.Before(o.Opened) || o.MarkObserved.Before(o.Closed) {
				rows.Close()
				t.Fatal("missing exchange-priced settlement", o.Asset, o.Status, o.RefundReason)
			}
			seen[o.Asset] = true
			t.Logf("%s %s settled %s at %s → %s USD; exchange trade times %s and %s", o.Asset, o.Duration, o.Status, o.Entry, o.Exit, o.EntryObserved, o.MarkObserved)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			t.Fatal("timed out waiting for live settlement")
		case <-time.After(time.Second):
		}
	}
	var notices int
	if err := s.DB.QueryRow("SELECT count(*) FROM paper_notices WHERE room='#test' AND operation='bet' AND body LIKE '%' || ? || '%'", KrakenSource).Scan(&notices); err != nil || notices != 2 {
		t.Fatal("channel settlements", notices, err)
	}
}
