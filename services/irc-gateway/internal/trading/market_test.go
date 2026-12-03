package trading

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"lolo.local/irc-gateway/internal/state"
)

const sampleHeader = "\"sep=;\"\nTrading date and time;Instrument identification code;Price;Price currency;Price notation;Venue of execution;Trading system;Flags;Transaction identification code\n"

func TestMarketProvidersAndCoverage(t *testing.T) {
	f := gameFixture(t)
	traded := monday.Add(-16 * time.Minute)
	file := string(nordic) + traded.In(marketZone).Format("2006-01-02T1504")
	row := func(at time.Time, price, venue, currency, flag, id string) string {
		return fmt.Sprintf("%s;FI0009000681;%s;%s;MONE;%s;CLOB;%s;%s\n", at.Format(time.RFC3339Nano), price, currency, venue, flag, id)
	}
	report := sampleHeader + row(traded, "7.6", "XHEL", "EUR", "", "one") + row(traded.Add(time.Second), "88", "XHEL", "EUR", "", "two") + row(traded.Add(2*time.Second), "88", "XHEL", "EUR", "CANC", "two") + row(traded.Add(3*time.Second), "99", "XSTO", "SEK", "", "three")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/coins/") {
			if r.Header.Get("x-api-key") != "test" || r.Method != "POST" {
				t.Error("crypto auth or method")
			}
		} else if r.Header.Get("x-api-key") != "" {
			t.Error("credential sent to public exchange")
		}
		switch r.URL.Path {
		case "/coins/map":
			fmt.Fprint(w, `[{"code":"BTC","name":"Bitcoin","rate":67890.12,"cap":100000,"volume":3500,"delta":{"day":1.02}}]`)
		case "/coins/single/history":
			fmt.Fprintf(w, `{"history":[{"date":%d,"rate":105},{"date":%d,"rate":100}]}`, monday.UnixMilli(), monday.Add(-time.Hour).UnixMilli())
		case "/directory":
			fmt.Fprint(w, `{"data":{"instrumentListing":{"rows":[{"fullName":"Fixture AB","symbol":"FIX","isin":"SE0000000001","currency":"SEK","micCode":"XSTO"}]}}}`)
		case "/api/regulatory/trade-reports":
			json.NewEncoder(w).Encode(map[string]any{"reports": []string{"unexpected", file}})
		case "/api/regulatory/trade-report/download":
			if r.URL.Query().Get("fileName") != file {
				t.Error("unexpected report")
			}
			fmt.Fprint(w, report)
		default:
			t.Error("unexpected provider path", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	f.stockURL, f.cryptoURL, f.directoryURL = srv.URL, srv.URL, srv.URL+"/directory"
	steps := []struct {
		args  map[string]string
		wants []string
	}{
		{map[string]string{"action": "quote", "assets": "Nokia"}, []string{"7.6", "exchange_time", StockSource}},
		{map[string]string{"action": "compare", "assets": "BTC,NOKIA"}, []string{"67890.12", "XHEL", CryptoSource, StockSource}},
		{map[string]string{"action": "history", "assets": "NOKIA", "period": "24h"}, []string{`"first":7.6`, `"last":7.6`, "EUR", "available observations"}},
		{map[string]string{"action": "history", "assets": "BTC", "period": "24h"}, []string{`"first":100`, `"last":105`, CryptoSource}},
		{map[string]string{"action": "search", "assets": "Fixture", "class": "stock"}, []string{"stock:SE0000000001:XSTO:SEK", "Fixture AB"}},
	}
	for _, tc := range steps {
		r := f.Lookup(t.Context(), tc.args)
		b, _ := json.Marshal(r)
		if r.Status != "ok" {
			t.Fatalf("%v: %s", tc.args, b)
		}
		for _, want := range tc.wants {
			if !strings.Contains(string(b), want) {
				t.Fatalf("%v: missing %s in %s", tc.args, want, b)
			}
		}
		if tc.args["action"] != "search" && len(r.SourceURLs) == 0 {
			t.Fatal("missing verified sources")
		}
	}
	var n int
	if err := f.DB.QueryRow("SELECT count(*) FROM paper_members").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if r := f.Lookup(t.Context(), map[string]string{"action": "quote", "assets": "UNKNOWN"}); r.Status != "asset_lookup_required" {
		t.Fatal(r)
	}
	if _, err := f.DB.Exec("INSERT OR REPLACE INTO paper_credits VALUES(?,1360)", monday.Format(time.DateOnly)+"lookup"); err != nil {
		t.Fatal(err)
	}
	if r := f.Lookup(t.Context(), map[string]string{"action": "quote", "assets": "BTC"}); r.Status != "market_quota" {
		t.Fatal(r)
	}
}

func TestCryptoCreditAndMissingPrices(t *testing.T) {
	f := gameFixture(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `[{"code":"BTC","rate":null}]`) }))
	defer srv.Close()
	f.cryptoURL = srv.URL
	r := f.Lookup(t.Context(), map[string]string{"action": "quote", "assets": "BTC"})
	if r.Status != "market_unavailable" || len(r.SourceURLs) > 0 {
		t.Fatal(r)
	}
	f.key = ""
	if r = f.Lookup(t.Context(), map[string]string{"action": "quote", "assets": "BTC"}); r.Status != "crypto_unconfigured" {
		t.Fatal(r)
	}
}

func TestMissingStockSessionActivityAndCash(t *testing.T) {
	f := gameFixture(t)
	f.success("join", "A", "join")
	f.success("first", "A", "open", "asset", "Nokia", "stake", "100", "side", "long")
	f.applyAt(monday.Add(time.Second), "NOKIA", 10)
	f.applyAt(monday.Add(time.Minute), "NOKIA", 11)
	f.success("second", "A", "open", "asset", "KONE", "stake", "100", "side", "short")
	f.nowAt = monday.AddDate(0, 0, 2)
	if err := f.closeStockGap(t.Context(), nordic, f.nowAt, monday.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if v := f.success("portfolio", "A", "portfolio"); v["available_usd"] != "10010.00" {
		t.Fatal(v)
	}
	for id, want := range map[string]string{"first": "trade_feed_gap", "second": "trade_refunded"} {
		log, err := f.DB.TaskLog(t.Context(), state.TaskRef{ID: id}, "#room", 0, f.nowAt.Add(time.Second))
		if err != nil || !slices.ContainsFunc(log.Events, func(e state.TaskEvent) bool { return e.Kind == "trade" && e.Tool == "trading_game" && e.Status == want }) {
			t.Fatal(log, err)
		}
		log, err = f.DB.TaskLog(t.Context(), state.TaskRef{ID: id}, "#other", 0, f.nowAt.Add(time.Second))
		if err != nil || len(log.Events) > 0 {
			t.Fatal(log, err)
		}
	}
	fri := time.Date(2026, 12, 4, 18, 0, 0, 0, marketZone)
	if nordic.cashSessionBetween(fri, fri.AddDate(0, 0, 3).Add(-9*time.Hour)) {
		t.Fatal("weekend treated as a data gap")
	}
}

func TestExchangeEmptyMinute(t *testing.T) {
	ticks, err := parseReport([]byte("\"sep=;\"\r\n"))
	if err != nil || len(ticks) != 0 {
		t.Fatal(ticks, err)
	}
	if _, err := parseReport(nil); err == nil {
		t.Fatal("empty HTTP body passed as an exchange report")
	}
}
