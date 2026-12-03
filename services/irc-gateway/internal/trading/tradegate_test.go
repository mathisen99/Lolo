package trading

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestTradegateMinuteSettlement(t *testing.T) {
	f := gameFixture(t)
	minute := monday.Truncate(time.Minute)
	file := string(tradegate) + minute.Format("2006-01-02T15_04.json.gz")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "" {
			t.Error("private credential on exchange request")
		}
		switch r.URL.Path {
		case "/api/DGAT-posttrade":
			json.NewEncoder(w).Encode(map[string]any{"CurrentFiles": []string{"../bad", file, "DGAT-posttrade-daily-2026-11-30.json.gz"}})
		case "/api/download/" + file:
			z := gzip.NewWriter(w)
			for idx, row := range []struct {
				id, p, venue, flags string
				sec                 int
			}{{"id0", "4", "XGAT", "", 0}, {"bad", "7", "XGAT", "ALGO", 2}, {"bad", "7", "XGAT", "CANC", 3}, {"other", "50", "XBER", "", 4}, {"deferred", "11", "XGAT", "LRGS", 5}, {"exit", "110", "XGAT", "ALGO", 12}, {"entry", "100", "XGAT", "ALGO", 8}} {
				fmt.Fprintf(z, `{"rts":1,"tradingDateAndTime":%q,"instrumentIdentificationCode":"US67066G1040","price":%s,"priceCurrency":"EUR","priceNotation":"MONE","venueOfExecution":%q,"transactionIdentificationCode":%q,"flags":%q,"messageId":"m%d"}`+"\n", minute.Add(time.Duration(row.sec)*time.Second).Format(time.RFC3339), row.p, row.venue, row.id, row.flags, idx)
			}
			z.Close()
		default:
			t.Error("unexpected exchange path", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	f.tradegateURL = srv.URL
	f.success("stock", "A", "open", "side", "long", "asset", "stock:US67066G1040:XGAT:EUR", "stake", "100", "take_profit", "10%")
	f.success("nordic", "B", "open", "side", "long", "asset", "Nokia", "stake", "100")
	if _, err := f.DB.Exec("INSERT INTO paper_reports VALUES(?,?)", f.DB.Network, string(nordic)+"2099-12-24T1000"); err != nil {
		t.Fatal(err)
	}
	f.nowAt = minute.Add(16 * time.Minute)
	if err := f.stockStep(t.Context(), tradegate); err != nil {
		t.Fatal(err)
	}
	if err := f.stockStep(t.Context(), tradegate); err != nil {
		t.Fatal(err)
	}
	if p := f.success("portfolio", "A", "portfolio"); p["available_usd"] != "10010.00" {
		t.Fatal(p)
	}
	if err := f.closeStockGap(t.Context(), tradegate, f.nowAt, minute); err != nil {
		t.Fatal(err)
	}
	if p := f.success("portfolio", "B", "portfolio"); p["total_positions"] != float64(1) {
		t.Fatal(p)
	}
	for _, a := range []map[string]string{{"action": "quote", "assets": "NVIDIA"}, {"action": "history", "assets": "NVDA", "period": "1h"}} {
		r := f.Lookup(t.Context(), a)
		raw, _ := json.Marshal(r)
		if r.Status != "ok" || len(r.SourceURLs) != 1 || r.SourceURLs[0] != TradegateSource || !strings.Contains(string(raw), "110") || !strings.Contains(string(raw), "XGAT") {
			t.Fatal(string(raw))
		}
	}
	for _, s := range []string{"Google", "Alphabet", "GOOGL"} {
		r := f.Lookup(t.Context(), map[string]string{"action": "search", "class": "stock", "assets": s})
		if r.Count != 1 || !r.Data.([]searchHit)[0].Playable {
			t.Fatal(r)
		}
	}
}

// Replay an isolated NVDA order over recent, already published exchange trades.
func TestLiveTradegatePosition(t *testing.T) {
	if os.Getenv("LOLO_LIVE_TRADEGATE") != "1" {
		t.Skip("opt-in stock exchange replay")
	}
	f := gameFixture(t)
	f.Service.now = time.Now
	files, err := f.tradegateReports(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var last time.Time
	for j := len(files) - 1; j >= 0; j-- {
		at, _ := tradegate.fileTime(files[j])
		if tradegate.cashMinute(at) {
			last = at
			break
		}
	}
	if last.IsZero() {
		t.Fatal("no session minutes")
	}
	start := last.Add(-8 * time.Minute)
	f.nowAt = start
	f.success("live-stock", "A", "open", "side", "long", "asset", "NVIDIA", "stake", "100", "duration", "1m")
	if err := f.stockStep(t.Context(), tradegate); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err := f.DB.QueryRow("SELECT detail FROM paper_orders WHERE active=0").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var o Order
	if err := json.Unmarshal(raw, &o); err != nil || o.Status != "trade_expired" || !o.Opened.After(start) || o.Closed.Before(o.Opened.Add(time.Minute)) || o.Entry <= 0 || o.Exit <= 0 {
		t.Fatal(o, err)
	}
	t.Logf("NVDA XGAT entered at %s EUR (%s), exited at %s EUR (%s), returned $%s on $100", o.Entry, o.Opened, o.Exit, o.Closed, dollars(o.Returned))
}
