// Weekly scores are snapshots of a continuing portfolio. The account ID stays
// with its orders when its scoring week changes.
package trading

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

type Standing struct {
	Nick            string
	Equity          string `json:"equity_usd"`
	Gain            string `json:"weekly_gain_usd"`
	Rank            int
	person          string
	equity, opening int64
}

type leagueWallet struct {
	Standing
	id, cash           int64
	open               int
	eligible, practice bool
}

func (s *Service) wallets(tx *sql.Tx, room string, week int64) ([]leagueWallet, error) {
	rows, err := tx.Query(`SELECT a.id,a.person,a.nick,a.cash,a.practice,coalesce(w.opening,?),coalesce(w.eligible,EXISTS(SELECT 1 FROM paper_orders prior WHERE prior.account=a.id)),o.detail
		FROM paper_accounts a LEFT JOIN paper_scores w ON w.account=a.id AND w.week=a.week
		LEFT JOIN paper_orders o ON o.account=a.id AND o.active=1
		WHERE a.network=? AND a.room=? AND a.week=? ORDER BY a.id,o.id`, startingCash, s.DB.Network, room, week)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []leagueWallet
	for rows.Next() {
		var v leagueWallet
		var raw []byte
		if err = rows.Scan(&v.id, &v.person, &v.Nick, &v.cash, &v.practice, &v.opening, &v.eligible, &raw); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].id != v.id {
			v.equity = v.cash
			out = append(out, v)
		}
		if len(raw) > 0 {
			var o Order
			if err = json.Unmarshal(raw, &o); err != nil {
				return nil, err
			}
			w := &out[len(out)-1]
			w.equity += cashValue(o)
			w.open++
		}
	}
	return out, rows.Err()
}

func rank(list []Standing, wealth bool) []Standing {
	score := func(v Standing) int64 {
		if wealth {
			return v.equity
		}
		return v.equity - v.opening
	}
	slices.SortStableFunc(list, func(a, b Standing) int { return cmp.Compare(score(b), score(a)) })
	for i := range list {
		v := &list[i]
		v.Rank = i + 1
		if i > 0 && score(*v) == score(list[i-1]) {
			v.Rank = list[i-1].Rank
		}
		v.Equity = dollars(v.equity)
		v.Gain = dollars(v.equity - v.opening)
	}
	return list
}

func (s *Service) board(tx *sql.Tx, room string, week int64, wealth bool) ([]Standing, error) {
	wallets, err := s.wallets(tx, room, week)
	if err != nil {
		return nil, err
	}
	list := make([]Standing, 0, len(wallets))
	for _, w := range wallets {
		if !w.practice && (wealth || w.eligible) {
			list = append(list, w.Standing)
		}
	}
	return rank(list, wealth), nil
}

func (s *Service) previousBoard(tx *sql.Tx, room string, week int64) ([]Standing, error) {
	rows, err := tx.Query(`SELECT a.person,w.nick,w.closing,w.opening FROM paper_scores w JOIN paper_accounts a ON a.id=w.account
		WHERE a.network=? AND a.room=? AND w.week=? AND w.closing IS NOT NULL AND w.eligible=1 ORDER BY a.id`, s.DB.Network, room, week)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Standing{}
	for rows.Next() {
		var v Standing
		if err = rows.Scan(&v.person, &v.Nick, &v.equity, &v.opening); err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	return rank(list, false), rows.Err()
}

func (s *Service) advanceWeeks(tx *sql.Tx, start time.Time) error {
	// Finished legacy weeks can contain a returning player's last bankroll.
	// An older legacy row with a newer account keeps its historical result.
	rows, err := tx.Query(`SELECT room,week FROM paper_weeks WHERE network=? AND finished=0 AND week<?
		UNION SELECT room,week FROM paper_accounts a WHERE network=? AND week<? AND NOT EXISTS(
			SELECT 1 FROM paper_accounts n WHERE n.network=a.network AND n.room=a.room AND n.person=a.person AND n.week>a.week)
		ORDER BY 2,1`, s.DB.Network, start.Unix(), s.DB.Network, start.Unix())
	if err != nil {
		return err
	}
	type period struct {
		room string
		week int64
	}
	var due []period
	for rows.Next() {
		var p period
		if err = rows.Scan(&p.room, &p.week); err != nil {
			rows.Close()
			return err
		}
		due = append(due, p)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for _, p := range due {
		if err = s.advanceRoom(tx, p.room, p.week, start.Unix()); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) advanceRoom(tx *sql.Tx, room string, week, next int64) error {
	// The old weekly game could create a new account just before its scheduler
	// closed the previous one. Settle those superseded orders under their original week.
	var overlapping bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM paper_accounts a JOIN paper_orders o ON o.account=a.id AND o.active=1
		WHERE a.network=? AND a.room=? AND a.week=? AND EXISTS(SELECT 1 FROM paper_accounts n WHERE n.network=a.network AND n.room=a.room AND n.person=a.person AND n.week>a.week))`, s.DB.Network, room, week).Scan(&overlapping); err != nil {
		return err
	}
	if overlapping {
		orders, err := s.active(tx)
		if err != nil {
			return err
		}
		for i := range orders {
			r := &orders[i]
			if r.room != room || r.week != week {
				continue
			}
			var newer bool
			if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM paper_accounts WHERE network=? AND room=? AND person=? AND week>?)", s.DB.Network, room, r.person, week).Scan(&newer); err != nil {
				return err
			}
			if !newer {
				continue
			}
			status := "trade_week_closed"
			if r.Opened.IsZero() || r.Kind == "bet" {
				status = "trade_refunded"
			}
			if err = s.finish(tx, r, status, cashValue(r.Order), time.Unix(week, 0).In(leagueZone).AddDate(0, 0, 7)); err != nil {
				return err
			}
		}
	}
	wallets, err := s.wallets(tx, room, week)
	if err != nil {
		return err
	}
	for _, w := range wallets {
		_, err = tx.Exec(`INSERT INTO paper_scores(account,week,nick,opening,closing,eligible) VALUES(?,?,?,?,?,?)
			ON CONFLICT(account,week) DO UPDATE SET closing=excluded.closing,nick=excluded.nick,eligible=excluded.eligible WHERE paper_scores.closing IS NULL`, w.id, week, w.Nick, w.opening, w.equity, w.eligible && !w.practice)
		if err != nil {
			return err
		}
		opening := w.equity
		refill := w.cash == 0 && w.open == 0
		if refill {
			w.cash = startingCash
			opening = startingCash
			w.practice = false
		}
		moved, err := tx.Exec(`UPDATE paper_accounts AS a SET week=?,cash=?,practice=? WHERE id=? AND NOT EXISTS(
			SELECT 1 FROM paper_accounts n WHERE n.network=a.network AND n.room=a.room AND n.person=a.person AND n.week>a.week)`, next, w.cash, w.practice, w.id)
		if err != nil {
			return err
		}
		n, err := moved.RowsAffected()
		if err != nil {
			return err
		}
		if n > 0 {
			if refill {
				if err = s.notice(tx, room, w.person, "portfolio", fmt.Sprintf("%s · Monday refill · $10,000 in play money", w.Nick)); err != nil {
					return err
				}
			}
			if _, err = tx.Exec("INSERT INTO paper_scores(account,week,nick,opening,eligible) VALUES(?,?,?,?,?)", w.id, next, w.Nick, opening, w.open > 0 && !w.practice); err != nil {
				return err
			}
			if _, err = tx.Exec("INSERT OR IGNORE INTO paper_weeks(network,room,week) VALUES(?,?,?)", s.DB.Network, room, next); err != nil {
				return err
			}
		}
	}
	closed, err := tx.Exec("UPDATE paper_weeks SET finished=1 WHERE network=? AND room=? AND week=? AND finished=0", s.DB.Network, room, week)
	if err != nil {
		return err
	}
	n, err := closed.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	board, err := s.previousBoard(tx, room, week)
	if err != nil {
		return err
	}
	var names []string
	for _, p := range board {
		if p.Rank != 1 {
			break
		}
		names = append(names, p.Nick)
	}
	for len(names) > 0 {
		count := min(4, len(names))
		if err = s.notice(tx, room, "", "standings", fmt.Sprintf("Weekly trading crown · %s · weekly gain $%s", strings.Join(names[:count], ", "), board[0].Gain)); err != nil {
			return err
		}
		names = names[count:]
	}
	return nil
}
