package trading

import (
	"slices"
	"testing"
	"time"

	"lolo.local/irc-gateway/internal/state"
)

func TestAllInMarginAndRetry(t *testing.T) {
	f := gameFixture(t)
	open := func(stake, asset string) map[string]any {
		return f.success("position", "A", "open", "stake", stake, "asset", asset, "side", "long", "leverage", "3", "duration", "168h")
	}
	order := open("all", "₿")
	if order["stake_usd"] != "10000.00" || order["exposure_usd"] != "30000.00" || order["available_usd"] != "0.00" || open("100%", "BTC")["id"] != order["id"] {
		t.Fatal(order)
	}
	first := monday.Add(time.Second)
	f.applyAt(first, "BTC", 100)
	f.applyAt(first.Add(7*24*time.Hour-time.Second), "BTC", 110)
	portfolio := f.success("week", "A", "portfolio")
	if portfolio["available_usd"] != "0.00" || portfolio["equity_usd"] != "13000.00" {
		t.Fatal(portfolio)
	}
	f.applyAt(first.Add(7*24*time.Hour), "BTC", 105)
	if p := f.success("end", "A", "portfolio"); p["available_usd"] != "11500.00" {
		t.Fatal(p)
	}
}

func TestLimitProfitLiquidationAndCancellation(t *testing.T) {
	f := gameFixture(t)
	o := f.success("short", "A", "open", "asset", "NVDA", "side", "short", "stake", "25%", "leverage", "3", "limit", "100", "take_profit", "5%")
	if o["quote_venue"] != "XGAT" || o["quote_currency"] != "EUR" || o["price_source"] != TradegateSource || o["stake_usd"] != "2500.00" {
		t.Fatal(o)
	}
	f.applyAt(monday.Add(time.Second), "NVDA", 99)
	var pending int
	if err := f.DB.QueryRow("SELECT count(*) FROM paper_orders WHERE json_extract(detail,'$.Status')='pending'").Scan(&pending); err != nil || pending != 1 {
		t.Fatal(pending, err)
	}
	f.applyAt(monday.Add(2*time.Second), "NVDA", 100)
	f.success("edit", "A", "stop", "id", "1", "take_profit", "4%")
	f.applyAt(monday.Add(3*time.Second), "NVDA", 96)
	if p := f.success("portfolio", "A", "portfolio"); p["available_usd"] != "10300.00" {
		t.Fatal(p)
	}
	for _, id := range []string{"short", "edit"} {
		log, err := f.DB.TaskLog(t.Context(), state.TaskRef{ID: id}, "#room", 0, f.nowAt.Add(time.Second))
		if err != nil || !slices.ContainsFunc(log.Events, func(e state.TaskEvent) bool { return e.Tool == "trading_game" && e.Status == "trade_target_reached" }) {
			t.Fatal(log, err)
		}
		log, err = f.DB.TaskLog(t.Context(), state.TaskRef{ID: id}, "#other", 0, f.nowAt.Add(time.Second))
		if err != nil || len(log.Events) > 0 {
			t.Fatal(log, err)
		}
	}
	f.success("limit", "A", "open", "asset", "NVIDIA", "side", "long", "stake", "100", "limit", "90")
	f.success("cancel", "A", "close", "id", "2")
	f.applyAt(monday.Add(time.Minute), "NVDA", 88)
	f.success("margin", "A", "open", "asset", "NVDA", "side", "short", "stake", "300", "leverage", "10")
	f.applyAt(monday.Add(2*time.Minute), "NVDA", 100)
	f.applyAt(monday.Add(3*time.Minute), "NVDA", 200)
	if p := f.success("end", "A", "portfolio"); p["available_usd"] != "10000.00" {
		t.Fatal(p)
	}
	var n int
	if e := f.DB.QueryRow("SELECT count(*) FROM paper_orders WHERE active=0 AND json_extract(detail,'$.Status') IN ('trade_target_reached','trade_liquidated','trade_cancelled')").Scan(&n); e != nil || n != 3 {
		t.Fatal(n, e)
	}
}
