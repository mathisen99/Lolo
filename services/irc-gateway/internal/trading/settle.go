package trading

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Split struct {
	Asset         string
	At            time.Time
	After, Before int64
}

// Corporate actions use the issuer's effective trading date and new:old share ratio.
func ParseSplits(raw string) ([]Split, error) {
	var out []Split
	for _, entry := range strings.Fields(raw) {
		parts := strings.Split(entry, ",")
		if len(parts) != 4 {
			return nil, errors.New("invalid stock split entry")
		}
		i, ok := resolve(parts[0])
		at, e := time.ParseInLocation(time.DateOnly, parts[1], leagueZone)
		a, ea := strconv.ParseInt(parts[2], 10, 32)
		b, eb := strconv.ParseInt(parts[3], 10, 32)
		if !ok || !i.Playable || i.ISIN == "" || e != nil || ea != nil || eb != nil || a <= 0 || b <= 0 {
			return nil, errors.New("invalid stock split")
		}
		for _, v := range out {
			if v.Asset == i.Code && v.At.Equal(at) {
				return nil, errors.New("duplicate stock split")
			}
		}
		out = append(out, Split{i.Code, at, a, b})
	}
	slices.SortFunc(out, func(a, b Split) int { return a.At.Compare(b.At) })
	return out, nil
}
func (s *Service) SetSplits(actions []Split) { s.splits = slices.Clone(actions) }
func adjustPrice(p Price, split Split) Price {
	n := new(big.Int).Mul(big.NewInt(int64(p)), big.NewInt(split.Before))
	n.Add(n, big.NewInt(split.After/2))
	n.Quo(n, big.NewInt(split.After))
	return Price(n.Int64())
}

func (s *Service) active(tx *sql.Tx) ([]record, error) {
	rows, e := tx.Query(`SELECT o.id,o.detail,o.account,o.origin,a.room,a.nick,a.person,a.week FROM paper_orders o JOIN paper_accounts a ON a.id=o.account WHERE o.active AND a.network=? ORDER BY o.id`, s.DB.Network)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []record
	for rows.Next() {
		var r record
		var b []byte
		var id int64
		if e = rows.Scan(&id, &b, &r.account, &r.request, &r.room, &r.nick, &r.person, &r.week); e != nil {
			return nil, e
		}
		if e = json.Unmarshal(b, &r.Order); e != nil {
			return nil, e
		}
		r.ID = id
		out = append(out, r)
	}
	return out, rows.Err()
}
func (s *Service) notice(tx *sql.Tx, room, person, op, body string) error {
	_, e := tx.Exec("INSERT INTO paper_notices(network,room,person,operation,body) VALUES(?,?,?,?,?)", s.DB.Network, room, person, op, body)
	return e
}
func (s *Service) finish(tx *sql.Tx, r *record, status string, payout int64, at time.Time) error {
	r.Status = status
	r.Closed = at.UTC()
	r.Returned = payout
	r.Exit = r.Mark
	if _, e := tx.Exec("UPDATE paper_accounts SET cash=cash+? WHERE id=?", payout, r.account); e != nil {
		return e
	}
	if e := saveOrder(tx, r.Order, false); e != nil {
		return e
	}
	if e := s.DB.TradingEvent(tx, s.now(), r.room, r.request, status); e != nil {
		return e
	}
	var followup string
	switch status {
	case "trade_closed":
		followup = r.CloseRequest
	case "trade_stopped":
		followup = r.StopRequest
	}
	if followup != "" && followup != r.request {
		if err := s.DB.TradingEvent(tx, s.now(), r.room, followup, status); err != nil {
			return err
		}
	}
	reason := strings.ReplaceAll(strings.TrimPrefix(status, "trade_"), "_", " ")
	body := fmt.Sprintf("%s #%d %s %s · %s · $%s returned", r.nick, r.ID, r.Asset, r.Side, reason, dollars(payout))
	i, _ := resolve(r.Asset)
	if r.Entry > 0 && r.Exit > 0 && status != "trade_refunded" {
		body += fmt.Sprintf(" · %s → %s %s", r.Entry, r.Exit, i.Currency)
	}
	if i.ISIN == "" {
		body += " " + CryptoSource
	}
	return s.notice(tx, r.room, r.person, r.Kind, body)
}
func (s *Service) tickOrder(tx *sql.Tx, r *record, t Tick) (bool, error) {
	cutoff := time.Unix(r.week, 0).In(leagueZone).AddDate(0, 0, 7)
	if !t.At.After(r.Accepted) || !t.At.After(r.MarkAt) || t.At.After(cutoff) || t.At.Equal(cutoff) && r.Opened.IsZero() {
		return false, nil
	}
	if r.Kind == "bet" {
		entry := r.Due.Add(-r.Duration)
		target := r.Due
		if r.Opened.IsZero() {
			target = entry
		}
		if !t.At.Equal(target) {
			return false, nil
		}
	}
	newlyOpened := r.Opened.IsZero()
	if newlyOpened {
		r.Opened = t.At
		r.EntryObserved = t.Observed
		r.Entry = t.Price
		r.Basis = t.Price
		r.Status = "open"
		if r.Kind != "bet" && r.Duration > 0 {
			r.Due = t.At.Add(r.Duration)
		}
	} else {
		for _, split := range s.splits {
			if split.Asset == r.Asset && r.MarkAt.Before(split.At) && !t.At.Before(split.At) {
				r.Basis = adjustPrice(r.Basis, split)
				r.StopPrice = adjustPrice(r.StopPrice, split)
				for idx, st := range r.Stops {
					if !st.Percent && st.After.Before(split.At) {
						r.Stops[idx].Value = adjustPrice(st.Value, split)
					}
				}
			}
		}
	}
	r.Mark = t.Price
	r.MarkAt = t.At
	r.MarkObserved = t.Observed
	for len(r.Stops) > 0 && t.At.After(r.Stops[0].After) {
		r.StopPrice = stopPrice(r.Stops[0], r.Order)
		r.StopRequest = r.Stops[0].Request
		r.Stops = r.Stops[1:]
	}
	if r.Kind == "bet" && !newlyOpened {
		status, payout := "trade_lost", int64(0)
		if r.Mark == r.Entry {
			status, payout = "trade_tied", r.Stake
		} else if (r.Mark > r.Entry) == (r.Side == "up") {
			status, payout = "trade_won", 2*r.Stake
		}
		return true, s.finish(tx, r, status, payout, t.At)
	}
	if r.Kind != "bet" {
		payout := cashValue(r.Order)
		status := ""
		switch {
		case payout == 0:
			status = "trade_liquidated"
		case r.StopPrice > 0 && (r.Side == "long" && r.Mark <= r.StopPrice || r.Side == "short" && r.Mark >= r.StopPrice):
			status = "trade_stopped"
		case !r.CloseAfter.IsZero() && t.At.After(r.CloseAfter):
			status = "trade_closed"
		case !r.Due.IsZero() && !t.At.Before(r.Due):
			status = "trade_expired"
		}
		if status != "" {
			return true, s.finish(tx, r, status, payout, t.At)
		}
	}
	if newlyOpened {
		if e := s.DB.TradingEvent(tx, s.now(), r.room, r.request, "trade_opened"); e != nil {
			return false, e
		}
		i, _ := resolve(r.Asset)
		if i.ISIN != "" {
			if e := s.notice(tx, r.room, r.person, r.Kind, fmt.Sprintf("%s #%d %s %s filled at %s %s (%s exchange time)", r.nick, r.ID, r.Asset, r.Side, r.Entry, i.Currency, t.At.Format(time.RFC3339))); e != nil {
				return false, e
			}
		}
	}
	return false, nil
}

// Apply a full file or clock sample atomically with order changes, cash and notices.
func (s *Service) apply(ctx context.Context, ticks []Tick, now time.Time, file string, clock bool) error {
	tx, e := s.DB.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if file != "" {
		r, e := tx.Exec("INSERT OR IGNORE INTO paper_reports VALUES(?,?)", s.DB.Network, file)
		if e != nil {
			return e
		}
		if n, _ := r.RowsAffected(); n == 0 {
			return nil
		}
		if e = storeReport(tx, ticks); e != nil {
			return e
		}
	}
	orders, e := s.active(tx)
	if e != nil {
		return e
	}
	byAsset := map[string][]Tick{}
	for _, t := range ticks {
		i, ok := resolve(t.Asset)
		if !ok || !i.Playable || t.Price <= 0 || i.ISIN != "" && (i.Venue != t.Venue || i.Currency != t.Currency) {
			continue
		}
		byAsset[i.Code] = append(byAsset[i.Code], t)
	}
	for idx := range orders {
		r := &orders[idx]
		previous := r.MarkAt
		finished := false
		for _, t := range byAsset[r.Asset] {
			finished, e = s.tickOrder(tx, r, t)
			if e != nil {
				return e
			}
			if finished {
				break
			}
		}
		if finished {
			continue
		}
		if clock && r.Kind == "bet" {
			target := r.Due
			if r.Opened.IsZero() {
				target = target.Add(-r.Duration)
			}
			if now.After(target.Add(tolerance)) {
				if e = s.finish(tx, r, "trade_refunded", r.Stake, now); e != nil {
					return e
				}
				continue
			}
		}
		if !r.MarkAt.Equal(previous) {
			if e = saveOrder(tx, r.Order, true); e != nil {
				return e
			}
		}
	}
	return tx.Commit()
}
func (s *Service) openAssets(ctx context.Context) (map[string]bool, time.Time, error) {
	tx, e := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return nil, time.Time{}, e
	}
	defer tx.Rollback()
	rows, e := s.active(tx)
	if e != nil {
		return nil, time.Time{}, e
	}
	codes := map[string]bool{}
	var from time.Time
	for _, r := range rows {
		i, _ := resolve(r.Asset)
		if i.ISIN == "" {
			codes[i.Code] = true
			continue
		}
		at := r.MarkAt
		if at.IsZero() {
			at = r.Accepted
		}
		if from.IsZero() || at.Before(from) {
			from = at
		}
	}
	return codes, from, nil
}
func (s *Service) cryptoStep(ctx context.Context, start time.Time) error {
	codes, _, e := s.openAssets(ctx)
	if e != nil {
		return e
	}
	var names []string
	for name := range codes {
		names = append(names, name)
	}
	slices.Sort(names)
	var ticks []Tick
	if len(names) > 0 && s.now().Sub(start) <= tolerance {
		limited, stop := context.WithDeadline(ctx, start.Add(tolerance))
		coins, err := s.coinMap(limited, names, true)
		stop()
		at := s.now().UTC()
		if err == nil && !at.After(start.Add(tolerance)) {
			for _, coin := range coins {
				n, ok := scaled(coin.Rate.String(), 100000000)
				if ok {
					ticks = append(ticks, Tick{Asset: coin.Code, Price: Price(n), At: start.UTC(), Observed: at, Currency: "USD", Venue: "Live Coin Watch"})
				}
			}
		}
	}
	return s.apply(ctx, ticks, s.now(), "", true)
}
func (s *Service) stockStep(ctx context.Context) error {
	_, from, e := s.openAssets(ctx)
	if e != nil || from.IsZero() {
		return e
	}
	files, e := s.reports(ctx)
	if e != nil {
		return e
	}
	if len(files) == 0 {
		return nil
	}
	earliest, _ := fileTime(files[0])
	// Report names cover every publication minute, including empty minutes.
	// An archive that rotated past an unprocessed session cannot price its stops.
	var latest string
	if e = s.DB.QueryRowContext(ctx, "SELECT coalesce(max(file),'') FROM paper_reports WHERE network=?", s.DB.Network).Scan(&latest); e != nil {
		return e
	}
	cursor, err := fileTime(latest)
	if err == nil && cursor.Add(time.Minute).After(from) {
		from = cursor.Add(time.Minute)
	}
	if cashSessionBetween(from, earliest) {
		if e = s.closeStockGap(ctx, earliest, from); e != nil {
			return e
		}
	}
	done := 0
	for _, file := range files {
		t, e := fileTime(file)
		if e != nil || !t.Add(time.Minute).After(from) {
			continue
		}
		var processed bool
		if e = s.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM paper_reports WHERE network=? AND file=?)", s.DB.Network, file).Scan(&processed); e != nil {
			return e
		}
		if processed {
			continue
		}
		ticks, e := s.report(ctx, file)
		if e != nil {
			return e
		}
		if e = s.apply(ctx, ticks, s.now(), file, false); e != nil {
			return e
		}
		done++
		if done >= 24 {
			break
		}
	}
	return nil
}
func (s *Service) rollover(ctx context.Context, now time.Time) error {
	tx, e := s.DB.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	start := weekStart(now)
	rows, e := tx.Query("SELECT room,week FROM paper_weeks WHERE network=? AND finished=0 AND week<? ORDER BY week", s.DB.Network, start.Unix())
	if e != nil {
		return e
	}
	type season struct {
		room string
		week int64
	}
	var due []season
	for rows.Next() {
		var d season
		if e = rows.Scan(&d.room, &d.week); e != nil {
			rows.Close()
			return e
		}
		due = append(due, d)
	}
	rows.Close()
	if e = rows.Err(); e != nil || len(due) == 0 {
		return e
	}
	orders, e := s.active(tx)
	if e != nil {
		return e
	}
	for i := range orders {
		r := &orders[i]
		if r.week >= start.Unix() {
			continue
		}
		status := "trade_week_closed"
		if r.Opened.IsZero() || r.Kind == "bet" {
			status = "trade_refunded"
		}
		if e = s.finish(tx, r, status, cashValue(r.Order), time.Unix(r.week, 0).In(leagueZone).AddDate(0, 0, 7)); e != nil {
			return e
		}
	}
	for _, d := range due {
		board, e := s.board(tx, d.room, d.week)
		if e != nil {
			return e
		}
		var names []string
		for _, p := range board {
			if p.Rank != 1 {
				break
			}
			names = append(names, p.Nick)
		}
		if len(names) > 0 {
			for len(names) > 0 {
				size := min(4, len(names))
				if e = s.notice(tx, d.room, "", "standings", fmt.Sprintf("Weekly trading crown · %s · $%s", strings.Join(names[:size], ", "), board[0].Equity)); e != nil {
					return e
				}
				names = names[size:]
			}
		}
		if _, e = tx.Exec("UPDATE paper_weeks SET finished=1 WHERE network=? AND room=? AND week=?", s.DB.Network, d.room, d.week); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (s *Service) Run(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for ctx.Err() == nil {
			if err := s.stockStep(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("Stock game data unavailable")
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	defer wg.Wait()
	lastWeekCheck := time.Time{}
	for ctx.Err() == nil {
		next := s.now().Truncate(slot).Add(slot)
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if err := s.cryptoStep(ctx, next); err != nil && ctx.Err() == nil {
			slog.Warn("Could not settle crypto game")
		}
		if s.now().Sub(lastWeekCheck) >= time.Minute {
			if err := s.rollover(ctx, s.now()); err != nil {
				slog.Warn("Could not finish trading week")
			} else {
				lastWeekCheck = s.now()
			}
		}
	}
}
