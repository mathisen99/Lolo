package trading

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const krakenVenue = "Kraken"
const KrakenSource = "https://pro.kraken.com/app/trade"
const quickRecovery = 15 * time.Minute

var krakenPairs = map[string]string{"BTC": "XXBTZUSD", "ETH": "XETHZUSD", "SOL": "SOLUSD"}

type boundary struct {
	asset string
	at    time.Time
}

func (o Order) quickSource() string {
	return KrakenSource + "/" + strings.ToLower(o.Asset) + "-usd"
}

func (o Order) nextBoundary() boundary {
	at := o.Due
	if o.Opened.IsZero() {
		at = at.Add(-o.Duration)
	}
	return boundary{o.Asset, at.UTC()}
}

// Kraken's since cursor is exclusive. Starting one nanosecond before the
// boundary makes the first exchange trade repeatable even after a restart.
func (s *Service) quickPrice(ctx context.Context, b boundary) (Tick, error) {
	pair, ok := krakenPairs[b.asset]
	if !ok {
		return Tick{}, errors.New("unsupported quick-round asset")
	}
	query := url.Values{"pair": {pair}, "since": {strconv.FormatInt(b.at.UnixNano()-1, 10)}, "count": {"3"}}
	raw, err := s.get(ctx, http.MethodGet, s.krakenURL+"?"+query.Encode(), nil, false)
	if err != nil {
		return Tick{}, err
	}
	var data struct {
		Error  []string
		Result map[string]json.RawMessage
	}
	if err = json.Unmarshal(raw, &data); err != nil {
		return Tick{}, err
	}
	if len(data.Error) > 0 || data.Result[pair] == nil {
		return Tick{}, errors.New("exchange trade history unavailable")
	}
	var rows [][]json.RawMessage
	if err = json.Unmarshal(data.Result[pair], &rows); err != nil {
		return Tick{}, err
	}
	for _, row := range rows {
		if len(row) < 3 {
			return Tick{}, errors.New("incomplete exchange trade")
		}
		var price string
		if err = json.Unmarshal(row[0], &price); err != nil {
			return Tick{}, err
		}
		p, valid := scaled(price, 100000000)
		ns, ok := scaled(string(row[2]), int64(time.Second))
		if !valid || !ok {
			return Tick{}, errors.New("invalid exchange trade")
		}
		ts := time.Unix(0, ns).UTC()
		if ts.Before(b.at) {
			continue
		}
		if !ts.Before(b.at.Add(time.Minute)) {
			return Tick{}, errNoBoundaryTrade
		}
		return Tick{Asset: b.asset, Price: Price(p), At: b.at, Observed: ts, Currency: "USD", Venue: krakenVenue}, nil
	}
	return Tick{}, sql.ErrNoRows // The next trade might not be published yet.
}

var errNoBoundaryTrade = errors.New("no Kraken USD trade in the boundary minute")

func (s *Service) dueBoundaries(ctx context.Context, now time.Time) ([]boundary, error) {
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	orders, err := s.active(tx)
	if err != nil {
		return nil, err
	}
	seen := map[boundary]bool{}
	var pending []boundary
	for _, r := range orders {
		b := r.nextBoundary()
		if r.QuoteVenue == krakenVenue && !now.Before(b.at) && !seen[b] {
			seen[b] = true
			pending = append(pending, b)
		}
	}
	slices.SortStableFunc(pending, func(a, b boundary) int { return a.at.Compare(b.at) })
	return pending, nil
}

func (s *Service) refundBoundary(ctx context.Context, b boundary, reason string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := s.now()
	if err = s.advanceWeeks(tx, weekStart(now)); err != nil {
		return err
	}
	orders, err := s.active(tx)
	if err != nil {
		return err
	}
	for i := range orders {
		r := &orders[i]
		if r.QuoteVenue != krakenVenue || r.nextBoundary() != b {
			continue
		}
		phase := "expiry"
		if r.Opened.IsZero() {
			phase = "entry"
		}
		r.RefundReason = fmt.Sprintf("%s price unavailable: %s", phase, reason)
		if err = s.finish(tx, r, "trade_refunded", r.Stake, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Service) quickStep(ctx context.Context) error {
	pending, err := s.dueBoundaries(ctx, s.now())
	if err != nil {
		return err
	}
	for _, b := range pending {
		t, err := s.quickPrice(ctx, b)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		switch {
		case err == nil:
			err = s.apply(ctx, []Tick{t}, s.now(), "", false)
		case errors.Is(err, errNoBoundaryTrade):
			err = s.refundBoundary(ctx, b, "no USD trade in the boundary minute")
		case s.now().Before(b.at.Add(quickRecovery)):
			continue
		default:
			err = s.refundBoundary(ctx, b, "exchange history unavailable 15 minutes after the boundary")
		}
		if err != nil {
			return err
		}
	}
	return nil
}
