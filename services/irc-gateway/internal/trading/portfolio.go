package trading

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	v1 "lolo.local/contracts/v1"
)

type Standing struct {
	Nick   string
	Equity string `json:"equity_usd"`
	Rank   int
	cents  int64
	person string
}

func (s *Service) board(tx *sql.Tx, room string, week int64) ([]Standing, error) {
	rows, e := tx.Query(`SELECT a.person,a.nick,a.cash,o.detail FROM paper_accounts a LEFT JOIN paper_orders o ON o.account=a.id AND o.active WHERE a.network=? AND a.room=? AND a.week=? AND a.practice=0 ORDER BY a.id,o.id`, s.DB.Network, room, week)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var list []Standing
	for rows.Next() {
		var p, n string
		var cash int64
		var raw []byte
		if e = rows.Scan(&p, &n, &cash, &raw); e != nil {
			return nil, e
		}
		if len(list) == 0 || list[len(list)-1].person != p {
			list = append(list, Standing{Nick: n, person: p, cents: cash})
		}
		if len(raw) > 0 {
			var o Order
			if e = json.Unmarshal(raw, &o); e != nil {
				return nil, e
			}
			list[len(list)-1].cents += cashValue(o)
		}
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	slices.SortStableFunc(list, func(a, b Standing) int { return cmp.Compare(b.cents, a.cents) })
	for n := range list {
		v := &list[n]
		v.Rank = n + 1
		if n > 0 && list[n-1].cents == v.cents {
			v.Rank = list[n-1].Rank
		}
		v.Equity = dollars(v.cents)
	}
	return list, nil
}
func (s *Service) personal(tx *sql.Tx, op, room, p string, w int64) (v1.ToolResult, error) {
	var acct, cash int64
	var practice bool
	e := tx.QueryRow("SELECT id,cash,practice FROM paper_accounts WHERE network=? AND room=? AND person=? AND week=?", s.DB.Network, room, p, w).Scan(&acct, &cash, &practice)
	if errors.Is(e, sql.ErrNoRows) {
		var joined bool
		e = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM paper_members WHERE network=? AND room=? AND person=?)", s.DB.Network, room, p).Scan(&joined)
		if e != nil {
			return v1.ToolResult{}, e
		}
		if !joined {
			return reject("game_join_required"), nil
		}
		cash = startingCash
	} else if e != nil {
		return v1.ToolResult{}, e
	}
	active := op == "portfolio"
	query := "SELECT id,detail FROM paper_orders WHERE account=? AND active=? ORDER BY id DESC"
	if !active {
		query += " LIMIT 20"
	}
	rows, e := tx.Query(query, acct, active)
	if e != nil {
		return v1.ToolResult{}, e
	}
	var sources []string
	positions := make([]map[string]any, 0)
	total := 0
	equity := cash
	for rows.Next() {
		var id int64
		var b []byte
		if e = rows.Scan(&id, &b); e != nil {
			rows.Close()
			return v1.ToolResult{}, e
		}
		var o Order
		if e = json.Unmarshal(b, &o); e != nil {
			rows.Close()
			return v1.ToolResult{}, e
		}
		o.ID = id
		total++
		if len(positions) < 20 {
			positions = append(positions, positionView(o, active))
			if o.Entry > 0 {
				i, _ := resolve(o.Asset)
				source := CryptoSource
				if i.ISIN != "" {
					source = StockSource
				}
				if !slices.Contains(sources, source) {
					sources = append(sources, source)
				}
			}
		}
		if active {
			equity += cashValue(o)
		}
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return v1.ToolResult{}, e
	}
	if !active {
		r := result(positions)
		r.Count = len(positions)
		r.SourceURLs = sources
		return r, nil
	}
	board, e := s.board(tx, room, w)
	rank := 0
	for _, v := range board {
		if v.person == p {
			rank = v.Rank
		}
	}
	r := result(map[string]any{"available_usd": dollars(cash), "equity_usd": dollars(equity), "profit_loss_usd": fmt.Sprintf("%.2f", float64(equity-startingCash)/100), "positions": positions, "total_positions": total, "room_rank": rank, "practice": practice})
	r.SourceURLs = sources
	return r, e
}

// Expose amounts in play dollars and substantiated prices in the listing's currency.
func positionView(o Order, active bool) map[string]any {
	i, _ := resolve(o.Asset)
	v := map[string]any{"id": o.ID, "asset": o.Asset, "side": o.Side, "kind": o.Kind, "status": o.Status,
		"stake_usd": dollars(o.Stake), "accepted_at": o.Accepted, "quote_currency": i.Currency}
	if active {
		v["value_usd"] = dollars(cashValue(o))
	} else {
		v["returned_usd"] = dollars(o.Returned)
		v["closed_at"] = o.Closed
	}
	if !o.Opened.IsZero() {
		v["entry_price"], v["entry_at"] = o.Entry, o.Opened
		v["last_price"], v["last_price_at"] = o.Mark, o.MarkAt
	}
	if !o.Due.IsZero() {
		v["expires_at"] = o.Due
	}
	if o.Duration > 0 {
		v["duration"] = o.Duration.String()
	}
	if o.StopPrice != 0 {
		v["active_stop_price"] = o.StopPrice
	}
	if len(o.Stops) > 0 {
		st := o.Stops[len(o.Stops)-1]
		value := st.Value.String()
		if st.Percent {
			value += "%"
		} else if st.Value == 0 {
			value = "none"
		}
		v["requested_stop"], v["requested_stop_after"] = value, st.After
	}
	if !o.CloseAfter.IsZero() {
		v["exit_requested_at"] = o.CloseAfter
	}
	return v
}
