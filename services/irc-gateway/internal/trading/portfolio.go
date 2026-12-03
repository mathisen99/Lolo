package trading

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	v1 "lolo.local/contracts/v1"
)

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

	args := []any{acct, active}
	if !active {
		query = "SELECT o.id,o.detail FROM paper_orders o JOIN paper_accounts a ON a.id=o.account WHERE a.network=? AND a.room=? AND a.person=? AND o.active=0 ORDER BY o.id DESC LIMIT 20"
		args = []any{s.DB.Network, room, p}
	}
	rows, e := tx.Query(query, args...)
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
				if o.QuoteVenue == krakenVenue {
					source = o.quickSource()
				} else if i.ISIN != "" {
					source = i.stockSource()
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
	var opening, priorGains int64
	e = tx.QueryRow("SELECT coalesce((SELECT opening FROM paper_scores WHERE account=? AND week=?),?),coalesce((SELECT sum(closing-opening) FROM paper_scores WHERE account IN (SELECT id FROM paper_accounts WHERE network=? AND room=? AND person=?) AND closing IS NOT NULL AND eligible=1),0)", acct, w, startingCash, s.DB.Network, room, p).Scan(&opening, &priorGains)
	if e != nil {
		return v1.ToolResult{}, e
	}
	board, e := s.board(tx, room, w, false)
	if e != nil {
		return v1.ToolResult{}, e
	}
	wealth, e := s.board(tx, room, w, true)
	if e != nil {
		return v1.ToolResult{}, e
	}
	playerRank := func(rows []Standing) int {
		for _, v := range rows {
			if v.person == p {
				return v.Rank
			}
		}
		return 0
	}
	r := result(map[string]any{"available_usd": dollars(cash), "equity_usd": dollars(equity), "weekly_gain_usd": dollars(equity - opening), "profit_loss_usd": dollars(priorGains + equity - opening), "positions": positions, "total_positions": total, "room_rank": playerRank(board), "all_time_rank": playerRank(wealth), "practice": practice})
	r.SourceURLs = sources
	return r, e
}

// Expose amounts in play dollars and substantiated prices in the listing's currency.
func positionView(o Order, active bool) map[string]any {
	i, _ := resolve(o.Asset)
	v := map[string]any{"id": o.ID, "asset": o.Asset, "side": o.Side, "kind": o.Kind, "status": o.Status,
		"stake_usd": dollars(o.Stake), "accepted_at": o.Accepted, "quote_currency": i.Currency}
	if o.Kind == "open" {
		v["leverage"], v["initial_exposure_usd"] = o.multiple(), o.exposure()
		if o.Limit > 0 {
			v["entry_limit"] = o.Limit
		}
		if o.TargetPrice > 0 {
			v["active_take_profit_price"] = o.TargetPrice
		}
		if len(o.Targets) > 0 {
			st := o.Targets[len(o.Targets)-1]
			v["requested_take_profit"], v["requested_take_profit_after"] = st.display(), st.After
		}
	}
	if i.ISIN != "" {
		v["quote_venue"], v["price_source"], v["delay_minutes"] = i.Venue, i.stockSource(), 15
	}
	if o.QuoteVenue == krakenVenue {
		v["price_source"] = o.quickSource()
		if !o.EntryObserved.IsZero() {
			v["entry_trade_at"] = o.EntryObserved
			v["last_trade_at"] = o.MarkObserved
		}
	}
	if o.RefundReason != "" {
		v["refund_reason"] = o.RefundReason
	}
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
		v["requested_stop"], v["requested_stop_after"] = st.display(), st.After
	}
	if !o.CloseAfter.IsZero() {
		v["exit_requested_at"] = o.CloseAfter
	}
	return v
}
