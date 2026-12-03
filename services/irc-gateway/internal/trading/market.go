// Package trading provides public market observations and the gateway's paper exchange.
package trading

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

const CryptoSource = "https://www.livecoinwatch.com"
const StockSource = "https://tradereports.nasdaq.com/shares/trade-reports/post-trade"
const slot = 10 * time.Second
const tolerance = 5 * time.Second

var marketZone = mustZone("Europe/Stockholm")
var leagueZone = mustZone("Europe/Mariehamn")

func mustZone(name string) *time.Location {
	z, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return z
}

type Instrument struct {
	Code, Name, ISIN, Venue, Currency string
	Playable                          bool
}

var instruments = []Instrument{
	{"BTC", "Bitcoin", "", "Live Coin Watch", "USD", true}, {"ETH", "Ethereum", "", "Live Coin Watch", "USD", true}, {"SOL", "Solana", "", "Live Coin Watch", "USD", true},
	{"NOKIA", "Nokia", "FI0009000681", "XHEL", "EUR", true}, {"KNEBV", "KONE B", "FI0009013403", "XHEL", "EUR", true},
	{"NESTE", "Neste", "FI0009013296", "XHEL", "EUR", false}, {"SAMPO", "Sampo", "FI4000552500", "XHEL", "EUR", false}, {"FORTUM", "Fortum", "FI0009007132", "XHEL", "EUR", false},
	{"NVDA", "NVIDIA", "US67066G1040", "XGAT", "EUR", true},
	{"AAPL", "Apple", "US0378331005", "XGAT", "EUR", true},
	{"MSFT", "Microsoft", "US5949181045", "XGAT", "EUR", true},
	{"AMZN", "Amazon", "US0231351067", "XGAT", "EUR", true},
	{"GOOGL", "Alphabet Class A", "US02079K3059", "XGAT", "EUR", true},
	{"META", "Meta Platforms", "US30303M1027", "XGAT", "EUR", true},
	{"TSLA", "Tesla", "US88160R1014", "XGAT", "EUR", true},
	{"AMD", "Advanced Micro Devices", "US0079031078", "XGAT", "EUR", true},
	{"INTC", "Intel", "US4581401001", "XGAT", "EUR", true},
	{"AVGO", "Broadcom", "US11135F1012", "XGAT", "EUR", true},
}
var instrumentAliases = map[string]string{"KONE": "KNEBV", "₿": "BTC", "GOOGLE": "GOOGL", "ALPHABET": "GOOGL", "FACEBOOK": "META", "ETHER": "ETH"}

var isinPattern = regexp.MustCompile("^[A-Z]{2}[A-Z0-9]{9}[0-9]$")
var coinPattern = regexp.MustCompile("^[A-Z0-9_]{1,20}$")

func resolve(s string) (Instrument, bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if code, ok := instrumentAliases[s]; ok {
		s = code
	}
	for _, i := range instruments {
		if s == i.Code || s == strings.ToUpper(i.Name) || (i.ISIN != "" && s == i.ISIN) {
			return i, true
		}
	}
	if isinPattern.MatchString(s) {
		return Instrument{Code: s, ISIN: s}, true
	}
	if coinPattern.MatchString(s) {
		return Instrument{Code: s, Venue: "Live Coin Watch", Currency: "USD"}, true
	}
	return Instrument{}, false
}

// Prices have eight fractional digits. Settlement rounds only the final dollar amount to cents.
type Price int64

func scaled(raw string, scale int64) (int64, bool) {
	if len(raw) > 40 || len(raw) == 0 {
		return 0, false
	}
	r, ok := new(big.Rat).SetString(raw)
	if !ok || r.Sign() <= 0 {
		return 0, false
	}
	r.Mul(r, big.NewRat(scale, 1))
	r.Add(r, big.NewRat(1, 2))
	n := new(big.Int).Quo(r.Num(), r.Denom())
	return n.Int64(), n.IsInt64() && n.Sign() > 0
}
func (p Price) String() string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%d.%08d", p/100000000, p%100000000), "0"), ".")
}
func (p Price) MarshalJSON() ([]byte, error) { return []byte(p.String()), nil }
func (p *Price) UnmarshalJSON(b []byte) error {
	if string(b) == "0" {
		*p = 0
		return nil
	}
	n, ok := scaled(string(b), 100000000)
	if !ok {
		return errors.New("invalid price")
	}
	*p = Price(n)
	return nil
}

type Tick struct {
	Asset           string
	Price           Price
	At, Observed    time.Time
	Venue, Currency string
}
type Service struct {
	catalogMu                sync.Mutex
	directory                []Instrument
	directoryAt              time.Time
	directoryURL             string
	DB                       *state.Store
	key, cryptoURL, stockURL string
	krakenURL, tradegateURL  string
	http                     *http.Client
	now                      func() time.Time

	stockMu   sync.Mutex
	splits    []Split
	stockHTTP *http.Client
}

func New(db *state.Store, key string) *Service {
	// Nasdaq's report service accepts HTTP/1.1 and can reset HTTP/2 streams.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Protocols = new(http.Protocols)
	transport.Protocols.SetHTTP1(true)
	transport.TLSClientConfig = &tls.Config{NextProtos: []string{"http/1.1"}, MinVersion: tls.VersionTLS12}
	redirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Service{DB: db, key: key, tradegateURL: "https://mfs.deutsche-boerse.com", krakenURL: "https://api.kraken.com/0/public/Trades", directoryURL: "https://api.nasdaq.com/api/nordic/screener/shares", cryptoURL: "https://api.livecoinwatch.com", stockURL: "https://tradereports.nasdaq.com",
		http:      &http.Client{Transport: http.DefaultTransport, Timeout: 12 * time.Second, CheckRedirect: redirect},
		stockHTTP: &http.Client{Transport: transport, Timeout: 12 * time.Second, CheckRedirect: redirect}, now: time.Now}
}
func (s *Service) get(ctx context.Context, method, url string, body []byte, crypto bool) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Lolo market data (noncommercial IRC game)")
	if crypto {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-api-key", s.key)
	}
	client := s.stockHTTP
	if crypto {
		client = s.http
	}
	r, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return nil, fmt.Errorf("market HTTP %d", r.StatusCode)
	}
	limit := int64(8 << 20)
	if strings.HasPrefix(url, s.stockURL+"/api/regulatory/trade-report/download?") {
		limit = 32 << 20
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if int64(len(b)) > limit {
		return nil, errors.New("oversize market response")
	}
	return b, err
}

var noKey = errors.New("crypto_unconfigured")
var quota = errors.New("market_quota")

func (s *Service) coins(ctx context.Context, path string, params any, target any, game bool) error {
	if s.key == "" {
		return noKey
	}
	maxCalls := 1360
	bucket := "lookup"
	if game {
		maxCalls = 8640
		bucket = "game"
	}
	day := s.now().UTC().Format(time.DateOnly) + bucket
	r, err := s.DB.ExecContext(ctx, "INSERT INTO paper_credits VALUES(?,1) ON CONFLICT(day) DO UPDATE SET used=used+1 WHERE used<?", day, maxCalls)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return quota
	}
	b, err := json.Marshal(params)
	if err != nil {
		return err
	}
	b, err = s.get(ctx, "POST", s.cryptoURL+path, b, true)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, target)
}

type Coin struct {
	Code   string             `json:"code"`
	Name   string             `json:"name,omitempty"`
	Rate   json.Number        `json:"rate"`
	Rank   int                `json:"rank,omitempty"`
	Cap    json.Number        `json:"cap,omitempty"`
	Volume json.Number        `json:"volume,omitempty"`
	Delta  map[string]float64 `json:"delta,omitempty"`
}

func (s *Service) coinMap(ctx context.Context, codes []string, game bool) ([]Coin, error) {
	var out []Coin
	err := s.coins(ctx, "/coins/map", map[string]any{"currency": "USD", "codes": codes, "limit": len(codes), "meta": true}, &out, game)
	return out, err
}
func failure(err error) v1.ToolResult {
	status := "market_unavailable"
	switch {
	case errors.Is(err, noKey):
		status = "crypto_unconfigured"
	case errors.Is(err, quota):
		status = "market_quota"
	case errors.Is(err, sql.ErrNoRows):
		status = "asset_unavailable"
	}
	return v1.ToolResult{Status: status}
}
func result(data any) v1.ToolResult { return v1.ToolResult{Status: "ok", Count: 1, Data: data} }
func validArgs(a map[string]string, fields ...string) bool {
	for k, v := range a {
		if k != "action" && v != "" && !slices.Contains(fields, k) {
			return false
		}
	}
	return true
}

func (s *Service) Lookup(ctx context.Context, a map[string]string) v1.ToolResult {
	bad := v1.ToolResult{Status: "invalid_arguments"}
	q := strings.TrimSpace(a["assets"])
	if a["action"] == "search" {
		if !validArgs(a, "assets", "class") {
			return bad
		}
		return s.search(ctx, q, a["class"])
	}
	names := strings.Split(q, ",")
	action := a["action"]
	if q == "" || len(names) > 5 || action == "compare" && len(names) < 2 || action != "compare" && len(names) != 1 {
		return bad
	}
	if action == "history" {
		if !validArgs(a, "assets", "period") {
			return bad
		}
		d, e := time.ParseDuration(a["period"])
		if e != nil || d <= 0 || d > 365*24*time.Hour {
			return bad
		}
		i, ok := lookupInstrument(q)
		if !ok {
			return reject("asset_lookup_required")
		}
		return s.history(ctx, i, d)
	}
	if action != "compare" && action != "quote" || !validArgs(a, "assets") {
		return bad
	}
	var data []any
	var links, codes []string
	for _, name := range names {
		i, ok := lookupInstrument(name)
		if !ok {
			return reject("asset_lookup_required")
		}
		if i.ISIN == "" {
			codes = append(codes, i.Code)
			continue
		}
		t, err := s.stockQuote(ctx, i)
		if err != nil {
			return failure(err)
		}
		src := i.stockSource()
		data = append(data, map[string]any{"instrument": i, "price": t.Price, "currency": t.Currency, "venue": t.Venue, "exchange_time": t.At, "delay_minutes": 15, "source": src})
		if !slices.Contains(links, src) {
			links = append(links, src)
		}
	}
	if len(codes) > 0 {
		cs, err := s.coinMap(ctx, codes, false)
		if err != nil {
			return failure(err)
		}
		for _, code := range codes {
			idx := slices.IndexFunc(cs, func(c Coin) bool { return c.Code == code })
			if idx < 0 {
				return failure(sql.ErrNoRows)
			}
			if _, valid := scaled(cs[idx].Rate.String(), 100000000); !valid {
				return failure(errors.New("invalid provider price"))
			}
			data = append(data, map[string]any{"quote": cs[idx], "currency": "USD", "observed_at": s.now().UTC(), "delta_units": "ratios, 1 means unchanged", "source": CryptoSource})
		}
		links = append(links, CryptoSource)
	}
	return v1.ToolResult{Status: "ok", Count: len(data), Data: data, SourceURLs: links}
}
func (s *Service) history(ctx context.Context, i Instrument, d time.Duration) v1.ToolResult {
	now := s.now().UTC()
	var first, last Tick
	var low, high Price
	count := 0
	src := CryptoSource
	add := func(t Tick) {
		if count == 0 {
			first = t
			low = t.Price
			high = t.Price
		}
		last = t
		low = min(low, t.Price)
		high = max(high, t.Price)
		count++
	}
	if i.ISIN != "" {
		src = i.stockSource()
		quote, err := s.stockQuote(ctx, i)
		if err != nil {
			return failure(err)
		}
		i.Venue, i.Currency = quote.Venue, quote.Currency
		if err = s.sampleStockHistory(ctx, i.feed(), now.Add(-d), now); err != nil && ctx.Err() != nil {
			return failure(err)
		}
		rows, e := s.DB.QueryContext(ctx, "SELECT at,price FROM paper_prices WHERE asset=? AND venue=? AND currency=? AND at BETWEEN ? AND ? ORDER BY at", i.ISIN, i.Venue, i.Currency, now.Add(-d).UnixNano(), now.UnixNano())
		if e != nil {
			return failure(e)
		}
		defer rows.Close()
		for rows.Next() {
			var at, n int64
			if e = rows.Scan(&at, &n); e != nil {
				return failure(e)
			}
			add(Tick{Price: Price(n), At: time.Unix(0, at).UTC()})
		}
		if e = rows.Err(); e != nil {
			return failure(e)
		}
	} else {
		type point struct {
			Date int64
			Rate json.Number
		}
		var h struct{ History []point }
		e := s.coins(ctx, "/coins/single/history", map[string]any{"code": i.Code, "currency": "USD", "start": now.Add(-d).UnixMilli(), "end": now.UnixMilli(), "meta": false}, &h, false)
		if e != nil {
			return failure(e)
		}
		slices.SortFunc(h.History, func(a, b point) int {
			return cmp.Compare(a.Date, b.Date)
		})
		for _, p := range h.History {
			n, ok := scaled(p.Rate.String(), 100000000)
			if ok && p.Date >= now.Add(-d).UnixMilli() && p.Date <= now.UnixMilli() {
				add(Tick{At: time.UnixMilli(p.Date).UTC(), Price: Price(n)})
			}
		}
	}
	if count == 0 {
		return failure(sql.ErrNoRows)
	}
	return v1.ToolResult{Status: "ok", Count: count, SourceURLs: []string{src}, Data: map[string]any{"instrument": i, "source": src, "observations": count, "coverage": "available observations only", "from": first.At, "through": last.At, "first": first.Price, "last": last.Price, "low": low, "high": high}}
}
func dollars(c int64) string {
	if c < 0 {
		return fmt.Sprintf("-%d.%02d", -(c / 100), -(c % 100))
	}
	return fmt.Sprintf("%d.%02d", c/100, c%100)
}
