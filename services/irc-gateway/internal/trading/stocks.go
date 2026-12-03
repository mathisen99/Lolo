package trading

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
)

type stockFeed string

const nordic stockFeed = "NordicEquity-posttrade-"
const tradegate stockFeed = "DGAT-posttrade-"
const TradegateSource = "https://mfs.deutsche-boerse.com/DGAT-posttrade"

func (i Instrument) feed() stockFeed {
	if i.Venue == "XGAT" {
		return tradegate
	}
	return nordic
}
func (i Instrument) stockSource() string {
	if i.feed() == tradegate {
		return TradegateSource
	}
	return StockSource
}
func (feed stockFeed) fileTime(name string) (time.Time, error) {
	stamp, ok := strings.CutPrefix(name, string(feed))
	if !ok {
		return time.Time{}, errors.New("invalid stock report name")
	}
	if feed == tradegate {
		return time.Parse("2006-01-02T15_04.json.gz", stamp)
	}
	return time.ParseInLocation("2006-01-02T1504", stamp, marketZone)
}
func (s *Service) reports(ctx context.Context, feed stockFeed) ([]string, error) {
	if feed == tradegate {
		return s.tradegateReports(ctx)
	}
	return s.nordicReports(ctx)
}
func (s *Service) report(ctx context.Context, feed stockFeed, file string) ([]Tick, error) {
	if feed == tradegate {
		return s.tradegateReport(ctx, file)
	}
	return s.nordicReport(ctx, file)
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
	feed := i.feed()
	files, err := s.reports(ctx, feed)
	if err != nil {
		if oldErr == nil {
			return old, nil
		}
		return Tick{}, err
	}
	// The exchange also lists empty publication minutes outside the cash session.
	var checked int
	for j := len(files) - 1; j >= 0 && checked < 12; j-- {
		stamp, _ := feed.fileTime(files[j])
		if !feed.cashMinute(stamp) {
			continue
		}
		if oldErr == nil && stamp.Add(time.Minute).Before(old.At) {
			break
		}
		checked++
		ticks, e := s.report(ctx, feed, files[j])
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
func (s *Service) sampleStockHistory(ctx context.Context, feed stockFeed, start, end time.Time) error {
	files, err := s.reports(ctx, feed)
	if err != nil {
		return err
	}
	files = slices.DeleteFunc(files, func(f string) bool {
		at, _ := feed.fileTime(f)
		return at.Before(start) || at.After(end) || !feed.cashMinute(at)
	})
	n := min(6, len(files))
	for idx := 0; idx < n; idx++ {
		file := files[idx*(len(files)-1)/max(1, n-1)]
		ticks, err := s.report(ctx, feed, file)
		if err != nil {
			return err
		}
		if err := s.cacheTicks(ctx, ticks); err != nil {
			return err
		}
	}
	return nil
}

func (feed stockFeed) session(day time.Time) (time.Time, time.Time) {
	day = day.In(marketZone)
	h, m, length := 9, 0, 8*time.Hour+31*time.Minute
	if feed == tradegate {
		h, m, length = 7, 30, 14*time.Hour+31*time.Minute
	}
	open := time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, marketZone)
	return open, open.Add(length)
}
func (feed stockFeed) cashMinute(at time.Time) bool {
	start, end := feed.session(at)
	return start.Weekday() != time.Saturday && start.Weekday() != time.Sunday && !at.Before(start) && at.Before(end)
}
func (feed stockFeed) cashSessionBetween(from, to time.Time) bool {
	if !from.Before(to) {
		return false
	}
	start, end := feed.session(from)
	for start.Before(to) {
		if start.Weekday() != time.Saturday && start.Weekday() != time.Sunday && from.Before(end) {
			return true
		}
		start, end = start.AddDate(0, 0, 1), end.AddDate(0, 0, 1)
	}
	return false
}

func (s *Service) closeStockGap(ctx context.Context, feed stockFeed, earliest, cursor time.Time) error {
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
		if i.ISIN == "" || i.feed() != feed || !from.Before(earliest) || !feed.cashSessionBetween(from, earliest) {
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
