package trading

import (
	"context"
	"net/http"
	"os"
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
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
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
	a := map[string]string{"action": "bet", "asset": "BTC", "side": "up", "stake": "50", "duration": "30s"}
	r, e = s.Trade(ctx, "#test", "player", "Player", "first-bet", a, time.Now(), true)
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
			t.Log("live 30-second BTC round", status)
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("live round timed out")
		case <-time.After(time.Second):
		}
	}
}
