package trading

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	v1 "lolo.local/contracts/v1"
)

// Snapshot runs against a read-only connection in one SQLite snapshot, so a
// settlement cannot appear both on the open board and in the realized records.
func (s *Service) Snapshot(ctx context.Context, reader *sql.DB, network string, at time.Time) (v1.TradingSnapshot, error) {
	snap := v1.TradingSnapshot{Network: network, AsOf: at.UTC(), Leagues: []v1.TradingLeague{}}
	tx, err := reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return snap, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT a.room,coalesce(c.name,a.room),max(a.week) FROM paper_accounts a LEFT JOIN channels c ON c.network=a.network AND c.key=a.room WHERE a.network=? AND a.practice=0 GROUP BY a.room ORDER BY a.room`, s.DB.Network)
	if err != nil {
		return snap, err
	}
	type channel struct {
		key, name string
		week      int64
	}
	var rooms []channel
	for rows.Next() {
		var room channel
		if err := rows.Scan(&room.key, &room.name, &room.week); err != nil {
			rows.Close()
			return snap, err
		}
		rooms = append(rooms, room)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return snap, err
	}
	for _, r := range rooms {
		league := v1.TradingLeague{Channel: r.name, Week: time.Unix(r.week, 0).UTC(), Active: []v1.PublicTrade{}, Recent: []v1.PublicTrade{}}
		wallets, err := s.wallets(tx, r.key, r.week)
		if err != nil {
			return snap, err
		}
		var wealth, weekly []Standing
		for _, w := range wallets {
			if w.practice {
				continue
			}
			wealth = append(wealth, w.Standing)
			if w.eligible {
				weekly = append(weekly, w.Standing)
			}
		}
		league.Wealth = publicRanks(rank(wealth, true))
		league.Weekly = publicRanks(rank(weekly, false))
		prev, err := s.previousBoard(tx, r.key, time.Unix(r.week, 0).In(leagueZone).AddDate(0, 0, -7).Unix())
		if err != nil {
			return snap, err
		}
		league.Previous = publicRanks(prev)
		if err := s.leagueTrades(ctx, tx, r.key, &league); err != nil {
			return snap, err
		}
		snap.Leagues = append(snap.Leagues, league)
	}
	return snap, tx.Commit()
}
func publicRanks(rows []Standing) []v1.TradingRank {
	out := make([]v1.TradingRank, 0, len(rows))
	for _, r := range rows {
		out = append(out, v1.TradingRank{Rank: r.Rank, Nick: r.Nick, Equity: r.equity, Gain: r.equity - r.opening})
	}
	return out
}
func (s *Service) leagueTrades(ctx context.Context, tx *sql.Tx, room string, league *v1.TradingLeague) error {
	// Aggregate all competitive settlements, including results outside the recent
	// list. Only active trades, records and the last 30 exits need their details.
	const scored = `WITH orders AS (
  SELECT o.id,o.active,o.detail,a.nick,
   json_extract(o.detail,'$.returned_cents')-json_extract(o.detail,'$.stake_cents') AS pnl,
   json_extract(o.detail,'$.Status') NOT IN ('trade_refunded','trade_cancelled','trade_feed_gap','trade_week_closed') AS competitive,
   json_extract(o.detail,'$.Closed') AS closed
  FROM paper_orders o JOIN paper_accounts a ON a.id=o.account
  WHERE a.network=? AND a.room=? AND a.practice=0)`
	if err := tx.QueryRowContext(ctx, scored+` SELECT count(*) FILTER(WHERE pnl>0),count(*) FILTER(WHERE pnl<0),count(*) FILTER(WHERE pnl=0) FROM orders WHERE active=0 AND competitive`, s.DB.Network, room).Scan(&league.Wins, &league.Losses, &league.Flat); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, scored+`, recent AS (SELECT id FROM orders WHERE active=0 ORDER BY substr(closed,1,19) DESC,rtrim(substr(closed,20),'Z') DESC,id DESC LIMIT 30),
 best AS (SELECT id FROM orders WHERE active=0 AND competitive AND pnl>0 ORDER BY pnl DESC,id LIMIT 1),
 worst AS (SELECT id FROM orders WHERE active=0 AND competitive AND pnl<0 ORDER BY pnl,id LIMIT 1)
 SELECT id,nick,detail,active,id IN recent,id IN best,id IN worst FROM orders WHERE active OR id IN recent OR id IN best OR id IN worst ORDER BY active DESC,substr(closed,1,19) DESC,rtrim(substr(closed,20),'Z') DESC,id DESC`, s.DB.Network, room)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var nick string
		var raw []byte
		var active, recent, best, worst bool
		if err := rows.Scan(&id, &nick, &raw, &active, &recent, &best, &worst); err != nil {
			return err
		}
		var o Order
		if err := json.Unmarshal(raw, &o); err != nil {
			return err
		}
		value := o.Returned
		if active {
			value = cashValue(o)
		}
		t := v1.PublicTrade{ID: id, Nick: nick, Asset: o.Asset, Side: o.Side, Kind: o.Kind, Status: o.Status, Stake: o.Stake, PnL: value - o.Stake, Leverage: o.multiple(), Accepted: o.Accepted, Opened: o.Opened, Expires: o.Due, Closed: o.Closed}
		if active {
			league.Active = append(league.Active, t)
		}
		if recent {
			league.Recent = append(league.Recent, t)
		}
		if best {
			league.Best = &t
		}
		if worst {
			league.Worst = &t
		}
	}
	return rows.Err()
}
