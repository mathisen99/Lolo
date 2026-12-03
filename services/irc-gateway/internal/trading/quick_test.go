package trading

import (
	"fmt"
	"lolo.local/irc-gateway/internal/state"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestQuickHistoryRecoversBothBoundaries(t *testing.T) {
	f := gameFixture(t)
	entry := monday.Truncate(slot).Add(slot)
	exit := entry.Add(time.Minute)
	var calls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "" || r.URL.Query().Get("pair") != "XXBTZUSD" {
			t.Error("wrong credentials or market")
		}
		if calls.Add(1) == 1 {
			http.Error(w, "unavailable", 503)
			return
		}
		after, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
		bound := time.Unix(0, after+1).UTC()
		price := 100
		if bound.Equal(exit) {
			price = 110
		} else if !bound.Equal(entry) {
			t.Error("wrong historical boundary", bound)
		}
		fmt.Fprintf(w, `{"error":[],"result":{"XXBTZUSD":[["%d","1",%d.1234567],["999","1",%d.5]],"last":"123"}}`, price, bound.Unix(), bound.Unix())
	}))
	defer api.Close()
	f.krakenURL = api.URL
	for _, player := range []string{"A", "B"} {
		f.success("go-"+player, player, "bet", "asset", "BTC", "side", "up", "stake", "100")
	}
	tick := func() {
		t.Helper()
		if err := f.quickStep(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	f.nowAt = entry.Add(2 * time.Second)
	tick()
	f.nowAt = exit.Add(20 * time.Minute)
	// The legacy clock cannot refund a historical round, even if a different
	// provider supplies a BTC quote and the gateway has missed the entire round.
	if err := f.apply(t.Context(), []Tick{{Asset: "BTC", At: entry, Price: 100, Venue: "Live Coin Watch", Currency: "USD"}}, f.nowAt, "", true); err != nil {
		t.Fatal(err)
	}
	if r := f.success("hold", "A", "portfolio"); r["available_usd"] != "9900.00" {
		t.Fatal(r)
	}
	f.Service = New(f.DB, "")
	f.now = func() time.Time { return f.nowAt }
	f.krakenURL = api.URL
	tick()
	tick()
	tick()
	if n := calls.Load(); n != 3 {
		t.Fatal("expected one fetch per shared boundary plus first failure", n)
	}
	for _, player := range []string{"A", "B"} {
		if r := f.success("done", player, "portfolio"); r["available_usd"] != "10100.00" {
			t.Fatal(r)
		}
		h := f.act("hist", player, "history")["data"].([]any)[0].(map[string]any)
		if h["status"] != "trade_won" || h["price_source"] != KrakenSource+"/btc-usd" || h["entry_trade_at"] != entry.Add(123456700*time.Nanosecond).Format(time.RFC3339Nano) || h["last_trade_at"] != exit.Add(123456700*time.Nanosecond).Format(time.RFC3339Nano) {
			t.Fatal(h)
		}
	}
	log, err := f.DB.TaskLog(t.Context(), state.TaskRef{ID: "go-A"}, "#room", 0, f.nowAt.Add(time.Second))
	if err != nil || !slices.ContainsFunc(log.Events, func(e state.TaskEvent) bool { return e.Tool == "trading_game" && e.Status == "trade_won" }) {
		t.Fatal("missing channel settlement", log, err)
	}
	other, err := f.DB.TaskLog(t.Context(), state.TaskRef{ID: "go-A"}, "#else", 0, f.nowAt.Add(time.Second))
	if err != nil || len(other.Events) != 0 {
		t.Fatal("settlement scope", other, err)
	}
	var notices int
	if err := f.DB.QueryRow("SELECT count(*) FROM paper_notices WHERE body LIKE '%' || ? || '%'", KrakenSource).Scan(&notices); err != nil || notices != 2 {
		t.Fatal(notices, err)
	}
}

func TestQuickHistoryRefundExplainsMissingBoundary(t *testing.T) {
	for _, test := range []struct{ name, reply, want string }{
		{"empty", `{"error":[],"result":{"XETHZUSD":[]}}`, "history unavailable"},
		{"invalid", `{"error":[],"result":{"XETHZUSD":[["bogus","1",100]]}}`, "history unavailable"},
		{"wrong pair", `{"error":[],"result":{"XXBTZUSD":[]}}`, "history unavailable"},
		{"late", fmt.Sprintf(`{"error":[],"result":{"XETHZUSD":[["5","1",%d]]}}`, monday.Truncate(slot).Add(slot+time.Minute).Unix()), "no USD trade"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := gameFixture(t)
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, test.reply) }))
			defer api.Close()
			f.key = ""
			f.krakenURL = api.URL
			f.success("bet", "A", "bet", "asset", "ETH", "side", "down", "stake", "200", "duration", "5m")
			f.nowAt = monday.Add(quickRecovery + 2*time.Minute)
			if err := f.quickStep(t.Context()); err != nil {
				t.Fatal(err)
			}
			v := f.success("balance", "A", "portfolio")
			if v["available_usd"] != "10000.00" {
				t.Fatal(v)
			}
			var notice string
			if err := f.DB.QueryRow("SELECT body FROM paper_notices").Scan(&notice); err != nil || !strings.Contains(notice, "entry price unavailable") || !strings.Contains(notice, test.want) {
				t.Fatal(notice, err)
			}
		})
	}
}
