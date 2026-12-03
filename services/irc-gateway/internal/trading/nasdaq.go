package trading

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
)

const reportPrefix = "NordicEquity-posttrade-"

func fileTime(name string) (time.Time, error) {
	return time.ParseInLocation("2006-01-02T1504", strings.TrimPrefix(name, reportPrefix), marketZone)
}
func (s *Service) reports(ctx context.Context) ([]string, error) {
	body, e := s.get(ctx, "GET", s.stockURL+"/api/regulatory/trade-reports?type=POST_TRADE&assetClass=EQUITY", nil, false)
	if e != nil {
		return nil, e
	}
	var r struct{ Reports []string }
	if e = json.Unmarshal(body, &r); e != nil {
		return nil, e
	}
	r.Reports = slices.DeleteFunc(r.Reports, func(f string) bool { _, err := fileTime(f); return !strings.HasPrefix(f, reportPrefix) || err != nil })
	slices.Sort(r.Reports)
	return r.Reports, nil
}
func (s *Service) report(ctx context.Context, file string) ([]Tick, error) {
	b, e := s.get(ctx, "GET", s.stockURL+"/api/regulatory/trade-report/download?type=POST_TRADE&assetClass=EQUITY&fileName="+url.QueryEscape(file), nil, false)
	if e != nil {
		return nil, e
	}
	ticks, err := parseReport(b)
	observed := s.now().UTC()
	for idx := range ticks {
		ticks[idx].Observed = observed
	}
	return ticks, err
}
func parseReport(b []byte) ([]Tick, error) {
	br := bufio.NewReader(bytes.NewReader(b))
	line, e := br.ReadString('\n')
	if e != nil {
		return nil, e
	}
	if strings.TrimSpace(strings.TrimPrefix(line, "\uFEFF")) != `"sep=;"` {
		return nil, errors.New("missing CSV separator")
	}
	r := csv.NewReader(br)
	r.Comma = ';'
	head, e := r.Read()
	// Nasdaq publishes just the separator directive for a minute with no trades.
	if e == io.EOF {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	index := map[string]int{}
	for n, h := range head {
		index[h] = n
	}
	for _, h := range []string{"Trading date and time", "Instrument identification code", "Price", "Price currency", "Price notation", "Venue of execution", "Trading system", "Flags", "Transaction identification code"} {
		if _, ok := index[h]; !ok {
			return nil, errors.New("unrecognized report columns")
		}
	}
	var ticks []Tick
	cancelled := map[string]bool{}
	type trade struct {
		t  Tick
		id string
	}
	var trades []trade
	for {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		cell := func(key string) string { return row[index[key]] }
		flags := cell("Flags")
		id := cell("Venue of execution") + cell("Transaction identification code")
		if strings.Contains(flags, "CANC") {
			cancelled[id] = true
			continue
		}
		if cell("Trading system") != "CLOB" || cell("Price notation") != "MONE" || strings.Contains(flags, "AMND") {
			continue
		}
		isin := cell("Instrument identification code")
		at, e := time.Parse(time.RFC3339Nano, cell("Trading date and time"))
		p, ok := scaled(cell("Price"), 100000000)
		if e != nil || !ok || !isinPattern.MatchString(isin) {
			continue
		}
		trades = append(trades, trade{Tick{Asset: isin, At: at.UTC(), Price: Price(p), Venue: cell("Venue of execution"), Currency: cell("Price currency")}, id})
	}
	for _, tr := range trades {
		if !cancelled[tr.id] {
			ticks = append(ticks, tr.t)
		}
	}
	sort.SliceStable(ticks, func(i, j int) bool { return ticks[i].At.Before(ticks[j].At) })
	return ticks, nil
}

// Keep a minute's last on-venue observation per instrument for public history.
// Settlement separately processes every eligible trade in exchange order.
func storeReport(tx *sql.Tx, ticks []Tick) error {
	last := map[[3]string]Tick{}
	for _, t := range ticks {
		last[[3]string{t.Asset, t.Venue, t.Currency}] = t
	}
	for _, t := range last {
		_, e := tx.Exec("INSERT OR IGNORE INTO paper_prices VALUES(?,?,?,?,?)", t.Asset, t.At.UnixNano(), int64(t.Price), t.Venue, t.Currency)
		if e != nil {
			return e
		}
	}
	return nil
}
func (s *Service) savedQuote(ctx context.Context, i Instrument) (Tick, error) {
	t := Tick{Asset: i.ISIN}
	var at int64
	e := s.DB.QueryRowContext(ctx, "SELECT at,price,venue,currency FROM paper_prices WHERE asset=? AND (?='' OR venue=?) AND (?='' OR currency=?) ORDER BY at DESC LIMIT 1", i.ISIN, i.Venue, i.Venue, i.Currency, i.Currency).Scan(&at, &t.Price, &t.Venue, &t.Currency)
	t.At = time.Unix(0, at).UTC()
	return t, e
}
func (s *Service) stockQuote(ctx context.Context, i Instrument) (Tick, error) {
	s.stockMu.Lock()
	defer s.stockMu.Unlock()
	old, oldErr := s.savedQuote(ctx, i)
	now := s.now()
	if oldErr == nil && now.Sub(old.At) < 17*time.Minute {
		return old, nil
	}
	files, err := s.reports(ctx)
	if err != nil {
		if oldErr == nil {
			return old, nil
		}
		return Tick{}, err
	}
	// The exchange also lists empty publication minutes outside the cash session.
	var checked int
	for j := len(files) - 1; j >= 0 && checked < 12; j-- {
		stamp, _ := fileTime(files[j])
		if !cashMinute(stamp) {
			continue
		}
		if oldErr == nil && stamp.Add(time.Minute).Before(old.At) {
			break
		}
		checked++
		ticks, e := s.report(ctx, files[j])
		if e != nil {
			return Tick{}, e
		}
		if e := s.cacheTicks(ctx, ticks); e != nil {
			return Tick{}, e
		}
		for _, t := range slices.Backward(ticks) {
			if t.Asset == i.ISIN && (i.Venue == "" || i.Venue == t.Venue) && (i.Currency == "" || i.Currency == t.Currency) {
				return t, nil
			}
		}
	}
	return old, oldErr
}

func (s *Service) cacheTicks(ctx context.Context, ticks []Tick) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := storeReport(tx, ticks); err != nil {
		return err
	}
	return tx.Commit()
}

// The public report index has a rolling window. Sample up to six available
// cash-session minutes across the requested period in addition to saved observations.
func (s *Service) sampleStockHistory(ctx context.Context, start, end time.Time) error {
	files, err := s.reports(ctx)
	if err != nil {
		return err
	}
	files = slices.DeleteFunc(files, func(f string) bool {
		at, _ := fileTime(f)
		return at.Before(start) || at.After(end) || !cashMinute(at)
	})
	n := min(6, len(files))
	for idx := 0; idx < n; idx++ {
		file := files[idx*(len(files)-1)/max(1, n-1)]
		ticks, err := s.report(ctx, file)
		if err != nil {
			return err
		}
		if err := s.cacheTicks(ctx, ticks); err != nil {
			return err
		}
	}
	return nil
}

func cashMinute(at time.Time) bool {
	at = at.In(marketZone)
	h, m, _ := at.Clock()
	return at.Weekday() != time.Saturday && at.Weekday() != time.Sunday && h >= 9 && (h < 17 || h == 17 && m <= 30)
}

// A weekend or an overnight closure by itself is not a missing trading session.
func cashSessionBetween(from, to time.Time) bool {
	if !from.Before(to) {
		return false
	}
	from = from.In(marketZone)
	for day := time.Date(from.Year(), from.Month(), from.Day(), 9, 0, 0, 0, marketZone); day.Before(to); day = day.AddDate(0, 0, 1) {
		if day.Weekday() != time.Saturday && day.Weekday() != time.Sunday && from.Before(day.Add(8*time.Hour+31*time.Minute)) {
			return true
		}
	}
	return false
}

func (s *Service) closeStockGap(ctx context.Context, earliest, cursor time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.advanceWeeks(tx, weekStart(s.now())); err != nil {
		return err
	}
	orders, err := s.active(tx)
	if err != nil {
		return err
	}
	for idx := range orders {
		r := &orders[idx]
		i, _ := resolve(r.Asset)
		from := cursor
		if r.Accepted.After(from) {
			from = r.Accepted
		}
		if r.MarkAt.After(from) {
			from = r.MarkAt
		}
		if i.ISIN == "" || !from.Before(earliest) || !cashSessionBetween(from, earliest) {
			continue
		}
		status := "trade_feed_gap"
		if r.Opened.IsZero() {
			status = "trade_refunded"
		}
		if err := s.finish(tx, r, status, cashValue(r.Order), s.now()); err != nil {
			return err
		}
	}
	return tx.Commit()
}
