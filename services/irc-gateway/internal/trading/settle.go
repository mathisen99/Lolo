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
	case "trade_cancelled", "trade_closed":
		followup = r.CloseRequest
	case "trade_target_reached":
		followup = r.TargetRequest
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
	if r.RefundReason != "" {
		body += " · " + r.RefundReason
	}
	if r.QuoteVenue == krakenVenue {
		body += " " + r.quickSource()
	} else if i.ISIN == "" {
		body += " " + CryptoSource
	} else {
		body += " " + i.stockSource()
	}
	return s.notice(tx, r.room, r.person, r.Kind, body)
}
func (s *Service) orderTrigger(st Stop, o Order, profit bool, at time.Time) Price {
	if !st.Percent {
		for _, split := range s.splits {
			if split.Asset == o.Asset && st.After.Before(split.At) && !at.Before(split.At) {
				st.Value = adjustPrice(st.Value, split)
			}
		}
	}
	return triggerPrice(st, o, profit)
}
func (s *Service) tickOrder(tx *sql.Tx, r *record, t Tick) (bool, error) {
	if (r.QuoteVenue == krakenVenue) != (t.Venue == krakenVenue) || !t.At.After(r.Accepted) || !t.At.After(r.MarkAt) {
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
	if newlyOpened && r.Limit > 0 {
		if !r.CloseAfter.IsZero() && t.At.After(r.CloseAfter) {
			return true, s.finish(tx, r, "trade_cancelled", r.Stake, t.At)
		}
		limit := r.Limit
		for _, split := range s.splits {
			if split.Asset == r.Asset && r.Accepted.Before(split.At) && !t.At.Before(split.At) {
				limit = adjustPrice(limit, split)
			}
		}
		if (r.Side == "long" && t.Price > limit) || (r.Side == "short" && t.Price < limit) {
			return false, nil
		}
	}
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
				r.TargetPrice = adjustPrice(r.TargetPrice, split)
			}
		}
	}
	r.Mark = t.Price
	r.MarkAt = t.At
	r.MarkObserved = t.Observed
	for len(r.Stops) > 0 && t.At.After(r.Stops[0].After) {
		r.StopPrice = s.orderTrigger(r.Stops[0], r.Order, false, t.At)
		r.StopRequest = r.Stops[0].Request
		r.Stops = r.Stops[1:]
	}
	for len(r.Targets) > 0 && t.At.After(r.Targets[0].After) {
		r.TargetPrice = s.orderTrigger(r.Targets[0], r.Order, true, t.At)
		r.TargetRequest = r.Targets[0].Request
		r.Targets = r.Targets[1:]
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
		case r.TargetPrice > 0 && (r.Side == "long" && r.Mark >= r.TargetPrice || r.Side == "short" && r.Mark <= r.TargetPrice):
			status = "trade_target_reached"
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
			if e := s.notice(tx, r.room, r.person, r.Kind, fmt.Sprintf("%s #%d %s %s filled at %s %s (%s exchange time)", r.nick, r.ID, r.Asset, r.Side, r.Entry, i.Currency+" on "+i.Venue, t.At.Format(time.RFC3339))); e != nil {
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
	if e = s.advanceWeeks(tx, weekStart(now)); e != nil {
		return e
	}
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
		if clock && r.Kind == "bet" && r.QuoteVenue != krakenVenue {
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
func (s *Service) openAssets(ctx context.Context) (map[string]bool, map[stockFeed]time.Time, error) {
	tx, e := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return nil, nil, e
	}
	defer tx.Rollback()
	rows, e := s.active(tx)
	if e != nil {
		return nil, nil, e
	}
	codes := map[string]bool{}
	from := make(map[stockFeed]time.Time)
	for _, r := range rows {
		if r.QuoteVenue == krakenVenue {
			continue
		}
		i, _ := resolve(r.Asset)
		if i.ISIN == "" {
			codes[i.Code] = true
			continue
		}
		at := r.MarkAt
		if at.IsZero() {
			at = r.Accepted
		}
		if first := from[i.feed()]; first.IsZero() || at.Before(first) {
			from[i.feed()] = at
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
func (s *Service) stockStep(ctx context.Context, feed stockFeed) error {
	_, starts, e := s.openAssets(ctx)
	from := starts[feed]
	if e != nil || from.IsZero() {
		return e
	}
	files, e := s.reports(ctx, feed)
	if e != nil {
		return e
	}
	if len(files) == 0 {
		return nil
	}
	earliest, _ := feed.fileTime(files[0])
	// Report names cover every publication minute, including empty minutes.
	// An archive that rotated past an unprocessed session cannot price its stops.
	var latest string
	if e = s.DB.QueryRowContext(ctx, "SELECT coalesce(max(file),'') FROM paper_reports WHERE network=? AND file GLOB ?", s.DB.Network, string(feed)+"*").Scan(&latest); e != nil {
		return e
	}
	cursor, err := feed.fileTime(latest)
	if err == nil && cursor.Add(time.Minute).After(from) {
		from = cursor.Add(time.Minute)
	}
	if feed.cashSessionBetween(from, earliest) {
		if e = s.closeStockGap(ctx, feed, earliest, from); e != nil {
			return e
		}
	}
	nextMinute := from
	if earliest.After(nextMinute) {
		nextMinute = earliest
	}
	done := 0
	for _, file := range files {
		t, e := feed.fileTime(file)
		if e != nil || !t.Add(time.Minute).After(from) || feed == tradegate && !feed.cashMinute(t) {
			continue
		}
		// A later file can appear before its predecessor. Let publication catch
		// up before treating a missing in-session minute as a feed gap.
		if feed == tradegate && feed.cashSessionBetween(nextMinute, t) {
			if s.now().Before(t.Add(25 * time.Minute)) {
				return nil
			}
			if err := s.closeStockGap(ctx, feed, t, nextMinute); err != nil {
				return err
			}
		}
		nextMinute = t.Add(time.Minute)
		var processed bool
		if e = s.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM paper_reports WHERE network=? AND file=?)", s.DB.Network, file).Scan(&processed); e != nil {
			return e
		}
		if processed {
			continue
		}
		ticks, e := s.report(ctx, feed, file)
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
	if e = s.advanceWeeks(tx, weekStart(now)); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Service) Run(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for ctx.Err() == nil {
			if err := s.quickStep(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("Could not settle exchange-priced quick round")
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	for _, feed := range []stockFeed{nordic, tradegate} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticker := time.NewTicker(time.Minute)
			defer ticker.Stop()
			for ctx.Err() == nil {
				if err := s.stockStep(ctx, feed); err != nil && ctx.Err() == nil {
					slog.Warn("Stock game data unavailable", "feed", string(feed))
				}
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	}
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
