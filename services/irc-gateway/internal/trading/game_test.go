package trading

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"lolo.local/irc-gateway/internal/state"
)

var monday = time.Date(2026, 11, 30, 10, 0, 1, 0, time.UTC)

type fixture struct {
	*Service
	t     *testing.T
	nowAt time.Time
}

func gameFixture(t *testing.T) *fixture {
	t.Helper()
	db, err := state.Open(t.TempDir(), "one", "test", "#room")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	f := &fixture{New(db, "test"), t, monday}
	f.Service.now = func() time.Time { return f.nowAt }
	return f
}
func (f *fixture) act(request, who, op string, fields ...string) map[string]any {
	f.t.Helper()
	args := map[string]string{"action": op}
	for i := 0; i < len(fields); i += 2 {
		args[fields[i]] = fields[i+1]
	}
	r, err := f.Trade(f.t.Context(), "#room", Player{Mask: who, Nick: who}, request, args, f.nowAt, true)
	if err != nil {
		f.t.Fatal(err)
	}
	b, _ := json.Marshal(r)
	var out map[string]any
	json.Unmarshal(b, &out)
	return out
}
func (f *fixture) success(request, who, op string, fields ...string) map[string]any {
	f.t.Helper()
	r := f.act(request, who, op, fields...)
	if r["status"] != "ok" {
		f.t.Fatal(r)
	}
	d, _ := r["data"].(map[string]any)
	return d
}
func (f *fixture) applyAt(at time.Time, asset string, usd int64) {
	f.t.Helper()
	f.nowAt = at
	t := Tick{Asset: asset, At: at, Price: Price(usd * 100000000), Venue: "Live Coin Watch", Currency: "USD"}
	if i, _ := resolve(asset); i.ISIN != "" {
		t.Asset, t.Venue, t.Currency = i.ISIN, i.Venue, i.Currency
	}
	ticks := []Tick{t}
	if t.Venue == "Live Coin Watch" {
		k := t
		k.Venue = krakenVenue
		k.Observed = at
		ticks = append(ticks, k)
	}
	if err := f.apply(f.t.Context(), ticks, at, "", true); err != nil {
		f.t.Fatal(err)
	}
}
func TestPlacementFeedBeforeFillAndOnRetry(t *testing.T) {
	for _, tc := range []struct{ asset, op, side, source string }{
		{"MSFT", "open", "long", TradegateSource}, {"Nokia", "open", "short", StockSource},
		{"BTC", "open", "long", CryptoSource}, {"ETH", "bet", "down", KrakenSource + "/eth-usd"},
	} {
		t.Run(tc.asset, func(t *testing.T) {
			f := gameFixture(t)
			args := []string{"asset", tc.asset, "side", tc.side, "stake", "100"}
			check := func(r map[string]any, source string) {
				t.Helper()
				want := []any{source}
				got, _ := r["source_urls"].([]any)
				if r["status"] != "ok" || !slices.Equal(got, want) || r["data"].(map[string]any)["price_source"] != source {
					t.Fatal(r)
				}
			}
			check(f.act("place", "Player", tc.op, args...), tc.source)
			portfolio := f.act("inspect", "Player", "portfolio")
			pos := portfolio["data"].(map[string]any)["positions"].([]any)[0].(map[string]any)
			if pos["price_source"] != tc.source || pos["status"] != "pending" || !slices.Equal(portfolio["source_urls"].([]any), []any{tc.source}) {
				t.Fatal(portfolio)
			}
			// The production receipt for an earlier placement had the provider
			// URL only in data. Replaying it must not reserve a second stake.
			if _, err := f.DB.Exec("UPDATE paper_receipts SET result=json_remove(result,'$.source_urls')"); err != nil {
				t.Fatal(err)
			}
			check(f.act("place", "Player", tc.op, args...), tc.source)
			if _, err := f.DB.Exec("UPDATE paper_receipts SET result=json_remove(result,'$.data.price_source')"); err != nil {
				t.Fatal(err)
			}
			legacy := tc.source
			if tc.op == "bet" {
				legacy = CryptoSource
			}
			check(f.act("place", "Player", tc.op, args...), legacy)
			if balance := f.success("after", "Player", "portfolio"); balance["available_usd"] != "9900.00" || balance["total_positions"] != float64(1) {
				t.Fatal(balance)
			}
		})
	}
}

func TestQuickBetAccounting(t *testing.T) {
	for _, tc := range []struct {
		name, side string
		exit       int64
		cash       string
	}{{"up wins", "up", 101, "10050.00"}, {"down wins", "down", 99, "10050.00"}, {"loses", "down", 101, "9950.00"}, {"flat", "up", 100, "10000.00"}} {
		t.Run(tc.name, func(t *testing.T) {
			f := gameFixture(t)
			args := []string{"asset", "BTC", "side", tc.side, "stake", "50"}
			entry := f.success("b", "A", "bet", args...)
			again := f.success("b", "A", "bet", "asset", "Bitcoin", "stake", "50.00", "side", tc.side, "duration", "1m")
			if entry["new_player"] != true || entry["starting_cash_usd"] != "10000.00" || entry["id"] != again["id"] {
				t.Fatal("duplicate stake")
			}
			if v := f.success("v", "A", "portfolio"); v["available_usd"] != "9950.00" || v["equity_usd"] != "10000.00" {
				t.Fatal(v)
			}
			start := monday.Truncate(slot).Add(slot)
			f.applyAt(start, "BTC", 100)
			// A gateway restart reloads the committed entry and stake.
			f.Service = New(f.DB, "test")
			f.Service.now = func() time.Time { return f.nowAt }
			f.applyAt(start.Add(time.Minute), "BTC", tc.exit)
			f.applyAt(start.Add(time.Minute), "BTC", tc.exit)
			if v := f.success("p", "A", "portfolio"); v["available_usd"] != tc.cash {
				t.Fatal(v)
			}
			var count int
			if e := f.DB.QueryRow("SELECT count(*) FROM paper_notices").Scan(&count); e != nil || count != 1 {
				t.Fatal(count, e)
			}
		})
	}
}
func TestMissingQuickSampleAndBoundaries(t *testing.T) {
	for _, missEntry := range []bool{false, true} {
		f := gameFixture(t)
		f.success("a", "A", "join")
		f.success("b", "A", "bet", "asset", "BTC", "stake", "100", "side", "up")
		start := monday.Truncate(slot).Add(slot)
		// Previously accepted LCW rounds keep their original price source and schedule.
		if _, err := f.DB.Exec("UPDATE paper_orders SET detail=json_remove(detail,'$.QuoteVenue')"); err != nil {
			t.Fatal(err)
		}
		if !missEntry {
			f.applyAt(start, "BTC", 100)
		}
		f.applyAt(start.Add(70*time.Second), "BTC", 150)
		if v := f.success("p", "A", "portfolio"); v["available_usd"] != "10000.00" {
			t.Fatal(v)
		}
	}
	f := gameFixture(t)
	f.success("a", "A", "join")
	for _, a := range [][]string{{"stake", "1001", "side", "up", "asset", "BTC"}, {"stake", "50", "side", "up", "asset", "NOKIA"}, {"stake", "5", "side", "long", "asset", "BTC"}, {"stake", "0.001", "side", "up", "asset", "BTC"}, {"stake", "50", "side", "up", "asset", "BTC", "duration", "10s"}, {"stake", "50", "side", "up", "asset", "BTC", "duration", "30s"}} {
		if r := f.act("bad", "A", "bet", a...); r["status"] == "ok" {
			t.Fatal(a)
		}
	}
}
func TestDelayedStockStopsAndSplits(t *testing.T) {
	f := gameFixture(t)
	f.success("j", "A", "join")
	r := f.success("o", "A", "open", "asset", "Nokia", "stake", "500", "side", "short", "stop", "3%", "duration", "4h")
	if r["stock_delay_minutes"] != float64(15) {
		t.Fatal(r)
	}
	f.applyAt(monday.Add(-time.Second), "NOKIA", 1)
	f.applyAt(monday.Add(time.Second), "NOKIA", 100)
	change := monday.Add(40 * time.Minute)
	f.nowAt = change
	f.success("s", "A", "stop", "id", "1", "stop", "5%")
	// The older, already executed trade must still be evaluated with the original stop.
	f.applyAt(change.Add(-time.Minute), "NOKIA", 104)
	if v := f.success("p", "A", "portfolio"); v["available_usd"] != "9980.00" {
		t.Fatal(v)
	}
	f.nowAt = monday
	f.success("o2", "A", "open", "asset", "KONE", "stake", "1000", "side", "long", "stop", "10%")
	f.applyAt(monday.Add(time.Second), "KNEBV", 100)
	f.splits, _ = ParseSplits("KNEBV,2026-12-01,2,1")
	next := monday.AddDate(0, 0, 1)
	f.applyAt(next, "KNEBV", 50)
	f.success("c", "A", "close", "id", "2")
	f.applyAt(next.Add(time.Second), "KNEBV", 55)
	if v := f.success("p", "A", "portfolio"); v["available_usd"] != "10080.00" {
		t.Fatal(v)
	}
	log, err := f.DB.TaskLog(t.Context(), state.TaskRef{ID: "c"}, "#room", 0, f.nowAt.Add(time.Second))
	if err != nil || len(log.Events) != 1 || log.Events[0].Status != "trade_closed" {
		t.Fatal(log, err)
	}
}
func TestWeeklyLeagueAndIdentity(t *testing.T) {
	f := gameFixture(t)
	f.success("join", "A", "join")
	f.success("join", "B", "join")
	f.success("o", "A", "open", "asset", "BTC", "stake", "500", "side", "long", "duration", "1h")
	if r := f.act("x", "B", "close", "id", "1"); r["status"] != "game_position_unavailable" {
		t.Fatal(r)
	}
	r, e := f.Trade(t.Context(), "#other", Player{Mask: "A", Nick: "A"}, "x", map[string]string{"action": "portfolio"}, monday, true)
	if e != nil || r.Status != "ok" || r.Data.(map[string]any)["new_player"] != true {
		t.Fatal(r, e)
	}
	f.applyAt(monday.Add(slot), "BTC", 100)
	f.applyAt(monday.Add(slot+time.Hour), "BTC", 110)
	if v := f.success("v", "A", "portfolio"); v["available_usd"] != "10050.00" {
		t.Fatal(v)
	}
	if e = f.rollover(t.Context(), monday.AddDate(0, 0, 7)); e != nil {
		t.Fatal(e)
	}
	f.nowAt = monday.AddDate(0, 0, 7)
	if v := f.success("v2", "A", "portfolio"); v["available_usd"] != "10050.00" || v["weekly_gain_usd"] != "0.00" {
		t.Fatal(v)
	}
	b := f.act("rank", "A", "standings", "week", "previous")["data"].([]any)
	if b[0].(map[string]any)["Nick"] != "A" {
		t.Fatal(b)
	}
}
func TestConcurrentReservationsAndBankruptcy(t *testing.T) {
	f := gameFixture(t)
	var wg sync.WaitGroup
	statuses := make(chan string, 2)
	for n := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := f.Trade(t.Context(), "#room", Player{Mask: "A", Nick: "A"}, fmt.Sprint(n), map[string]string{"action": "open", "asset": "BTC", "stake": "10000", "side": "short"}, monday, true)
			if err != nil {
				t.Error(err)
			}
			statuses <- r.Status
		}()
	}
	wg.Wait()
	close(statuses)
	n := 0
	for st := range statuses {
		if st == "ok" {
			n++
		}
	}
	if n != 1 {
		t.Fatal(n)
	}
	f.applyAt(monday.Add(slot), "BTC", 100)
	f.applyAt(monday.Add(2*slot), "BTC", 210)
	if r := f.act("practice", "A", "practice"); r["status"] != "game_refill_pending" {
		t.Fatal(r)
	}
	if v := f.success("before", "A", "portfolio"); v["available_usd"] != "0.00" {
		t.Fatal(v)
	}
	f.nowAt = monday.AddDate(0, 0, 7)
	if v := f.success("after", "A", "portfolio"); v["available_usd"] != "10000.00" || v["weekly_gain_usd"] != "0.00" || v["profit_loss_usd"] != "-10000.00" {
		t.Fatal(v)
	}

}

func TestFirstGameActionAndReadOnlyInspection(t *testing.T) {
	f := gameFixture(t)
	for _, op := range []string{"rules", "portfolio", "standings", "history"} {
		view := map[string]string{"action": op}
		if _, err := f.Trade(t.Context(), "#room", Player{Mask: op, Nick: op}, "inspect", view, monday, false); err != nil {
			t.Fatal(err)
		}
		r := f.success("first", op, op)
		if r["new_player"] != true || r["starting_cash_usd"] != "10000.00" {
			t.Fatal(op, r)
		}
		if r := f.success("second", op, "portfolio"); r["new_player"] != nil || r["available_usd"] != "10000.00" {
			t.Fatal(r)
		}
	}
	if r := f.act("overspend", "C", "bet", "asset", "BTC", "side", "up", "stake", "20000"); r["status"] != "game_insufficient_cash" || r["data"].(map[string]any)["new_player"] != true {
		t.Fatal(r)
	}
	if r := f.success("ok", "C", "portfolio"); r["new_player"] != nil || r["available_usd"] != "10000.00" {
		t.Fatal(r)
	}
	if r := f.act("bad", "B", "bet", "asset", "BTC", "side", "up", "stake", "junk"); r["status"] != "invalid_arguments" {
		t.Fatal(r)
	}
	if r := f.success("valid", "B", "bet", "asset", "BTC", "side", "up", "stake", "100"); r["new_player"] != true || r["available_usd"] != "9900.00" {
		t.Fatal(r)
	}
}

func TestContinuousPortfolioAndWeeklyGain(t *testing.T) {
	f := gameFixture(t)
	f.success("open", "Holder", "open", "asset", "BTC", "side", "long", "stake", "10000")
	f.applyAt(monday.Add(slot), "BTC", 100)
	f.applyAt(monday.Add(2*slot), "BTC", 200)
	f.success("open", "Other", "open", "asset", "SOL", "side", "long", "stake", "500")
	f.applyAt(monday.Add(3*slot), "SOL", 100)
	next := weekStart(monday).AddDate(0, 0, 7)
	f.nowAt = next.Add(-5 * time.Second)
	f.success("across", "Quick", "bet", "asset", "ETH", "side", "up", "stake", "100", "duration", "1m")
	// First price arrives on Monday before the periodic weekly job has run.
	f.applyAt(next, "ETH", 100)
	f.applyAt(next.Add(time.Minute), "ETH", 105)
	f.applyAt(next.Add(2*time.Minute), "BTC", 199)
	f.applyAt(next.Add(2*time.Minute), "SOL", 110)
	v := f.success("hold", "Holder", "portfolio")
	if v["available_usd"] != "0.00" || v["equity_usd"] != "19900.00" || v["weekly_gain_usd"] != "-100.00" || v["total_positions"] != float64(1) {
		t.Fatal(v)
	}
	for scope, want := range map[string]string{"previous": "Holder", "current": "Quick", "all_time": "Holder"} {
		r := f.act("rank", "Other", "standings", "week", scope)
		row := r["data"].([]any)[0].(map[string]any)
		if row["Nick"] != want {
			t.Fatal(scope, row)
		}
	}
	f.success("close", "Holder", "close", "id", "1")
	f.applyAt(next.Add(3*time.Minute), "BTC", 198)
	if v := f.success("closed", "Holder", "portfolio"); v["available_usd"] != "19800.00" || v["weekly_gain_usd"] != "-200.00" {
		t.Fatal(v)
	}
	if err := f.rollover(t.Context(), next); err != nil {
		t.Fatal(err)
	}
	var crowns int
	if err := f.DB.QueryRow("SELECT count(*) FROM paper_notices WHERE operation='standings'").Scan(&crowns); err != nil || crowns != 1 {
		t.Fatal(crowns, err)
	}
}

func TestReturningLegacyWalletAndSmallLoss(t *testing.T) {
	f := gameFixture(t)
	w := weekStart(monday).Unix()
	if _, err := f.DB.Exec("INSERT INTO paper_members VALUES('one','#room','A','A'); INSERT INTO paper_weeks VALUES('one','#room',?,1);", w); err != nil {
		t.Fatal(err)
	}
	if _, err := f.DB.Exec("INSERT INTO paper_accounts(network,room,person,nick,week,cash) VALUES('one','#room','A','A',?,1)", w); err != nil {
		t.Fatal(err)
	}
	f.nowAt = monday.AddDate(0, 0, 7)
	v := f.success("return", "A", "portfolio")
	if v["available_usd"] != "0.01" || v["weekly_gain_usd"] != "0.00" || v["new_player"] != nil {
		t.Fatal(v)
	}
	if dollars(-1) != "-0.01" || dollars(-101) != "-1.01" {
		t.Fatal("signed cents")
	}
}
