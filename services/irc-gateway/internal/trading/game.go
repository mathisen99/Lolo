package trading

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
)

const startingCash int64 = 1000000

var moneyPattern = regexp.MustCompile(`^[0-9]{1,14}(\.[0-9]{1,2})?$`)
var decimalPattern = regexp.MustCompile(`^[0-9]{1,12}(\.[0-9]{1,8})?$`)

type Stop struct {
	Request string `json:",omitempty"`
	Value   Price
	Percent bool
	After   time.Time
}
type Order struct {
	Leverage                                  int64  `json:",omitempty"`
	Limit, TargetPrice                        Price  `json:",omitempty"`
	Targets                                   []Stop `json:",omitempty"`
	TargetRequest                             string `json:",omitempty"`
	QuoteVenue, RefundReason                  string `json:",omitempty"`
	CloseRequest, StopRequest                 string `json:",omitempty"`
	ID                                        int64
	Asset, Side, Kind                         string
	Stake                                     int64 `json:"stake_cents"`
	Accepted, Opened, Due, CloseAfter, MarkAt time.Time
	EntryObserved, MarkObserved               time.Time
	Duration                                  time.Duration
	Entry, Basis, Mark, Exit, StopPrice       Price
	Stops                                     []Stop
	Status                                    string
	Returned                                  int64 `json:"returned_cents"`
	Closed                                    time.Time
}
type record struct {
	Order
	account                     int64
	request, room, nick, person string
	week                        int64
}

func weekStart(now time.Time) time.Time {
	d := now.In(leagueZone)
	mid := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, leagueZone)
	return mid.AddDate(0, 0, -(int(mid.Weekday())+6)%7)
}
func cashValue(o Order) int64 {
	if o.Kind == "bet" || o.Basis == 0 || o.Mark == 0 {
		return o.Stake
	}
	change := int64(o.Mark - o.Basis)
	if o.Side == "short" {
		change = -change
	}
	r := new(big.Rat).SetFrac(new(big.Int).Mul(big.NewInt(o.Stake), big.NewInt(change)), big.NewInt(int64(o.Basis)))
	r.Mul(r, big.NewRat(o.multiple(), 1))
	r.Add(r, big.NewRat(o.Stake, 1))
	if r.Sign() <= 0 {
		return 0
	}
	r.Add(r, big.NewRat(1, 2))
	n := new(big.Int).Quo(r.Num(), r.Denom())
	if !n.IsInt64() {
		return 1 << 62
	}
	return n.Int64()
}
func parseStop(s string, at time.Time) (Stop, bool) {
	st := Stop{After: at}
	if s == "none" {
		return st, true
	}
	raw, pct := strings.CutSuffix(s, "%")
	if !decimalPattern.MatchString(raw) {
		return st, false
	}
	n, ok := scaled(raw, 100000000)
	st.Value, st.Percent = Price(n), pct
	return st, ok
}
func parseTrigger(raw string, at time.Time, profit bool, side string) (Stop, bool) {
	st, ok := parseStop(raw, at)
	if st.Percent && st.Value >= 100*100000000 && (side == "long" && !profit || side == "short" && profit) {
		return st, false
	}
	return st, ok
}
func triggerPrice(st Stop, o Order, profit bool) Price {
	if !st.Percent {
		return st.Value
	}
	f := int64(100 * 100000000)
	adjust := int64(st.Value)
	if (o.Side == "long") != profit {
		adjust = -adjust
	}
	n := new(big.Int).Mul(big.NewInt(int64(o.Basis)), big.NewInt(f+adjust))
	n.Quo(n, big.NewInt(f))
	if !n.IsInt64() {
		return Price(1<<63 - 1)
	}
	return Price(n.Int64())
}
func bad() v1.ToolResult               { return v1.ToolResult{Status: "invalid_arguments"} }
func reject(code string) v1.ToolResult { return v1.ToolResult{Status: code} }
func rules(crypto bool) any {
	var playable []Instrument
	for _, i := range instruments {
		if i.Playable {
			playable = append(playable, i)
		}
	}
	return map[string]any{
		"currency": "fictional USD", "starting_cash": startingCash / 100,
		"week": "Monday midnight Europe/Mariehamn", "assets": playable, "crypto_configured": crypto, "quick_configured": true, "quick_price_source": KrakenSource, "quick_default_seconds": 60,
		"quick_seconds": []int{60, 300}, "quick_stake_max": 1000,
		"max_orders_per_minute": ordersPerMinute, "max_open_or_pending": activeOrderLimit,
		"quick_payout":        "win returns twice the stake, loss returns zero, an unchanged price returns the stake. Each boundary uses the first Kraken USD trade within the following minute. Delayed exchange data is retried.",
		"stock_delay_minutes": 15,
		"regular":             "Long and short positions use 1x to 10x isolated leverage (default 1x). Play-dollar return is stake times leverage times the listing’s percentage change. Maximum loss is the stake. Optional limit entry, stop loss, take profit and holding duration. Positions carry across weeks.",
		"weekly_score":        "change in marked equity from the start of the week; top gain wins",
		"all_time":            "current cash plus the marked value of open positions in this channel",
		"refill":              "At Monday reset, zero cash and no open positions restores $10,000. Refills do not count as gains.",
	}
}
func (s *Service) Trade(ctx context.Context, room string, player Player, request string, a map[string]string, now time.Time, canEnroll bool) (v1.ToolResult, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return v1.ToolResult{}, err
	}
	defer tx.Rollback()
	person, err := s.walletPerson(tx, room, player, canEnroll)
	if errors.Is(err, errRecovery) {
		return reject(errRecovery.Error()), nil
	}
	if err != nil {
		return v1.ToolResult{}, err
	}
	nick := player.Nick
	week := weekStart(now)
	if err = s.advanceWeeks(tx, week); err != nil {
		return v1.ToolResult{}, err
	}
	op := a["action"]
	read := toolspec.TradingGame.AllowsInspection(op)
	if read && !canEnroll {
		r, e := s.inspect(tx, room, person, week, a)
		if e != nil {
			return r, e
		}
		return r, tx.Commit()
	}
	key := receiptKey(a)
	if !read {
		var cached []byte
		lookup := func(k string) error {
			return tx.QueryRow("SELECT result FROM paper_receipts WHERE network=? AND room=? AND person=? AND request=? AND args=?", s.DB.Network, room, person, request, k).Scan(&cached)
		}
		err = lookup(key)
		if errors.Is(err, sql.ErrNoRows) && op == "bet" && a["duration"] == "" {
			// A gateway retry after an upgrade can refer to an old 30-second default.
			old := maps.Clone(a)
			old["duration"] = "30s"
			err = lookup(receiptKey(old))
		}
		if err == nil {
			var r v1.ToolResult
			err = json.Unmarshal(cached, &r)
			if data, ok := r.Data.(map[string]any); err == nil && ok && r.Status == "ok" && len(r.SourceURLs) == 0 && (op == "open" || op == "bet") {
				// Older receipts predate source metadata. Kraken placements
				// already recorded their pair URL; earlier quick bets used LCW.
				source, _ := data["price_source"].(string)
				if source == "" {
					asset, _ := data["asset"].(string)
					i, _ := resolve(asset)
					source = (Order{Asset: asset}).priceSource(i)
				}
				return placementReceipt(data, source), nil
			}
			return r, err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return v1.ToolResult{}, err
		}
	}
	fresh := false
	if canEnroll {
		ins, err := tx.Exec("INSERT OR IGNORE INTO paper_members VALUES(?,?,?,?)", s.DB.Network, room, person, nick)
		if err != nil {
			return v1.ToolResult{}, err
		}
		n, err := ins.RowsAffected()
		if err != nil {
			return v1.ToolResult{}, err
		}
		fresh = n == 1
	} else {
		var member bool
		err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM paper_members WHERE network=? AND room=? AND person=?)", s.DB.Network, room, person).Scan(&member)
		if err != nil {
			return v1.ToolResult{}, err
		}
		if !member {
			return reject("not_permitted"), nil
		}
	}
	if _, err = tx.Exec("INSERT OR IGNORE INTO paper_weeks(network,room,week) VALUES(?,?,?)", s.DB.Network, room, week.Unix()); err != nil {
		return v1.ToolResult{}, err
	}
	if _, err = tx.Exec("INSERT OR IGNORE INTO paper_accounts(network,room,person,nick,week,cash) VALUES(?,?,?,?,?,?)", s.DB.Network, room, person, nick, week.Unix(), startingCash); err != nil {
		return v1.ToolResult{}, err
	}
	if _, err = tx.Exec(`INSERT OR IGNORE INTO paper_scores(account,week,nick,opening,eligible)
		SELECT id,week,nick,?,EXISTS(SELECT 1 FROM paper_orders WHERE account=paper_accounts.id) FROM paper_accounts WHERE network=? AND room=? AND person=? AND week=?`, startingCash, s.DB.Network, room, person, week.Unix()); err != nil {
		return v1.ToolResult{}, err
	}
	var r v1.ToolResult
	if read {
		r, err = s.inspect(tx, room, person, week, a)
	} else {
		r, err = s.mutate(tx, room, person, request, week, now, a)
	}
	// A valid first game request opens the bankroll even if the order cannot
	// execute. Invalid tool arguments have no player-facing side effects.
	if err != nil || r.Status != "ok" && (!fresh || r.Status == "invalid_arguments") {
		return r, err
	}
	if fresh {
		data, ok := r.Data.(map[string]any)
		if !ok {
			data = map[string]any{}
			if r.Data != nil {
				data["result"] = r.Data
			}
		}
		data["new_player"] = true
		data["starting_cash_usd"] = dollars(startingCash)
		r.Data = data
	}
	if !read {
		body, err := json.Marshal(r)
		if err != nil {
			return r, err
		}
		if _, err = tx.Exec("INSERT INTO paper_receipts VALUES(?,?,?,?,?,?,?)", s.DB.Network, room, person, request, key, string(body), now.Unix()); err != nil {
			return r, err
		}
	}
	return r, tx.Commit()
}

func (s *Service) inspect(tx *sql.Tx, room, person string, week time.Time, a map[string]string) (v1.ToolResult, error) {
	switch a["action"] {
	case "rules":
		if validArgs(a) {
			return result(rules(s.key != "")), nil
		}
	case "standings":
		if !validArgs(a, "week") {
			return bad(), nil
		}
		switch a["week"] {
		case "previous":
			board, err := s.previousBoard(tx, room, week.AddDate(0, 0, -7).Unix())
			return result(board[:min(50, len(board))]), err
		case "", "current", "all_time":
		default:
			return bad(), nil
		}
		board, err := s.board(tx, room, week.Unix(), a["week"] == "all_time")
		return result(board[:min(50, len(board))]), err
	case "portfolio", "history":
		if validArgs(a) {
			return s.personal(tx, a["action"], room, person, week.Unix())
		}
	}
	return bad(), nil
}

// A worker can retry the same choice with an alias or an equivalent duration.
func receiptKey(args map[string]string) string {
	key := map[string]string{}
	for k, v := range args {
		if v != "" {
			key[k] = v
		}
	}
	if i, ok := lookupInstrument(key["asset"]); ok && i.Playable {
		key["asset"] = i.Code
	}
	if n, ok := stakePercent(key["stake"]); ok {
		key["stake"] = dollars(n) + "%"
	}
	if key["action"] == "open" && key["leverage"] != "" {
		if n, ok := orderLeverage(key["leverage"]); ok {
			if n == 1 {
				delete(key, "leverage")
			} else {
				key["leverage"] = strconv.FormatInt(n, 10)
			}
		}
	}
	if moneyPattern.MatchString(key["stake"]) {
		if n, ok := scaled(key["stake"], 100); ok {
			key["stake"] = dollars(n)
		}
	}
	if key["action"] == "bet" && key["duration"] == "" {
		key["duration"] = "1m"
	}
	if d, err := time.ParseDuration(key["duration"]); err == nil {
		key["duration"] = d.String()
	}
	for _, field := range []string{"stop", "take_profit", "limit"} {
		if stop, ok := parseStop(key[field], time.Time{}); ok && stop.Value > 0 {
			key[field] = stop.Value.String()
			if stop.Percent {
				key[field] += "%"
			}
		}
	}
	b, _ := json.Marshal(key)
	return string(b)
}

func (s *Service) mutate(tx *sql.Tx, room, person, req string, week, now time.Time, a map[string]string) (v1.ToolResult, error) {
	op := a["action"]
	var acct, cash int64
	var practice bool
	e := tx.QueryRow("SELECT id,cash,practice FROM paper_accounts WHERE network=? AND room=? AND person=? AND week=?", s.DB.Network, room, person, week.Unix()).Scan(&acct, &cash, &practice)
	if e != nil {
		return v1.ToolResult{}, e
	}
	switch op {
	case "join":
		if !validArgs(a) {
			return bad(), nil
		}
		return result(map[string]any{"cash_usd": dollars(cash), "week_ends": week.AddDate(0, 0, 7), "practice": practice}), nil
	case "practice":
		if !validArgs(a) {
			return bad(), nil
		}
		var active bool
		e = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM paper_orders WHERE account=? AND active)", acct).Scan(&active)
		if e != nil {
			return v1.ToolResult{}, e
		}
		if cash != 0 || active {
			return reject("game_bankroll_remaining"), nil
		}
		return v1.ToolResult{Status: "game_refill_pending", Data: map[string]any{"refill_at": week.AddDate(0, 0, 7), "refill_usd": dollars(startingCash)}}, nil
	case "open", "bet":
		if !validArgs(a, "asset", "stake", "side", "stop", "duration", "leverage", "limit", "take_profit") {
			return bad(), nil
		}
		stake, ok := stakeCents(a["stake"], cash)
		if !ok {
			return bad(), nil
		}
		if stake <= 0 || stake > cash {
			return reject("game_insufficient_cash"), nil
		}
		i, ok := lookupInstrument(a["asset"])
		if !ok || !i.Playable {
			return reject("game_asset_unplayable"), nil
		}
		if op == "open" && i.ISIN == "" && s.key == "" {
			return reject("crypto_unconfigured"), nil
		}
		o := Order{Accepted: now.UTC(), Asset: i.Code, Kind: op, Side: a["side"], Stake: stake, Status: "pending"}
		if a["duration"] != "" {
			d, e := time.ParseDuration(a["duration"])
			if e != nil || d <= 0 || d > 7*24*time.Hour {
				return bad(), nil
			}
			if op == "open" && d < time.Minute {
				return v1.ToolResult{Status: "invalid_arguments", Data: map[string]int{"minimum_seconds": 60}}, nil
			}
			o.Duration = d
		}
		if op == "bet" {
			if i.ISIN != "" || a["leverage"] != "" || a["limit"] != "" || a["take_profit"] != "" || a["stop"] != "" || !slices.Contains([]string{"up", "down"}, o.Side) || stake > 100000 {
				return bad(), nil
			}
			if o.Duration == 0 {
				o.Duration = time.Minute
			}
			if !slices.Contains([]time.Duration{time.Minute, 5 * time.Minute}, o.Duration) {
				return v1.ToolResult{Status: "invalid_arguments", Data: map[string]any{"supported_quick_seconds": []int{60, 300}, "minimum_seconds": 60}}, nil
			}
			o.QuoteVenue = krakenVenue
			o.Due = now.UTC().Truncate(slot).Add(slot + o.Duration)
		} else {
			leverage, valid := orderLeverage(a["leverage"])
			if !valid {
				return v1.ToolResult{Status: "invalid_arguments", Data: map[string]any{"min_leverage": 1, "max_leverage": maxLeverage}}, nil
			}
			o.Leverage = leverage
			if a["limit"] != "" {
				n, ok := scaled(a["limit"], 100000000)
				if !decimalPattern.MatchString(a["limit"]) || !ok {
					return bad(), nil
				}
				o.Limit = Price(n)
			}
			if a["take_profit"] != "" {
				st, ok := parseTrigger(a["take_profit"], now, true, o.Side)
				if !ok || st.Value == 0 {
					return bad(), nil
				}
				o.Targets = []Stop{st}
			}
			if o.Side != "long" && o.Side != "short" {
				return bad(), nil
			}
			if a["stop"] != "" {
				st, ok := parseTrigger(a["stop"], now, false, o.Side)
				if !ok || st.Value == 0 {
					return bad(), nil
				}
				o.Stops = []Stop{st}
			}
		}
		if limited, err := checkOrderLimits(tx, acct, now); err != nil || limited.Status != "" {
			return limited, err
		}
		raw, _ := json.Marshal(o)
		r, e := tx.Exec("INSERT INTO paper_orders(account,origin,asset,active,detail) VALUES(?,?,?,1,?)", acct, req, o.Asset, string(raw))
		if e != nil {
			return v1.ToolResult{}, e
		}
		o.ID, e = r.LastInsertId()
		if e != nil {
			return v1.ToolResult{}, e
		}
		if _, e = tx.Exec("UPDATE paper_accounts SET cash=cash-? WHERE id=?", stake, acct); e != nil {
			return v1.ToolResult{}, e
		}
		if _, e = tx.Exec("UPDATE paper_scores SET eligible=1 WHERE account=? AND week=?", acct, week.Unix()); e != nil {
			return v1.ToolResult{}, e
		}
		receipt := map[string]any{
			"id": o.ID, "status": "pending", "kind": op, "asset": i.Code, "side": o.Side,
			"stake_usd": dollars(stake), "available_usd": dollars(cash - stake), "practice": practice,
		}
		if op == "open" {
			receipt["leverage"], receipt["exposure_usd"] = o.multiple(), o.exposure()
			if o.multiple() > 1 {
				receipt["risk_notice"] = o.riskNotice()
			}
			if o.Limit > 0 {
				receipt["entry_limit"] = o.Limit
			}
			if a["take_profit"] != "" {
				receipt["take_profit"] = a["take_profit"]
			}
		}
		if i.ISIN != "" {
			receipt["quote_currency"], receipt["quote_venue"] = i.Currency, i.Venue
			receipt["stock_delay_minutes"] = 15
		}
		if o.Duration > 0 {
			receipt["holding_duration"] = o.Duration.String()
		}
		if !o.Due.IsZero() {
			receipt["quick_entry"] = o.Due.Add(-o.Duration)
			receipt["quick_expiry"] = o.Due
		}
		if a["stop"] != "" {
			receipt["stop"] = a["stop"]
		}
		return placementReceipt(receipt, o.priceSource(i)), nil
	case "close", "stop":
		if !validArgs(a, "id", "stop", "take_profit") || op == "close" && (a["stop"] != "" || a["take_profit"] != "") {
			return bad(), nil
		}
		id, e := strconv.ParseInt(a["id"], 10, 64)
		if e != nil || id < 1 {
			return bad(), nil
		}
		var raw []byte
		e = tx.QueryRow("SELECT detail FROM paper_orders WHERE id=? AND account=? AND active=1", id, acct).Scan(&raw)
		if errors.Is(e, sql.ErrNoRows) {
			return reject("game_position_unavailable"), nil
		}
		if e != nil {
			return v1.ToolResult{}, e
		}
		var o Order
		if e = json.Unmarshal(raw, &o); e != nil {
			return v1.ToolResult{}, e
		}
		if o.Kind == "bet" || !o.CloseAfter.IsZero() {
			return reject("game_position_unavailable"), nil
		}
		if op == "stop" {
			if a["stop"] == "" && a["take_profit"] == "" {
				return bad(), nil
			}
			for _, field := range []string{"stop", "take_profit"} {
				if a[field] == "" {
					continue
				}
				isTarget := field == "take_profit"
				st, ok := parseTrigger(a[field], now, isTarget, o.Side)
				if !ok {
					return bad(), nil
				}
				st.Request = req
				if isTarget {
					o.Targets = append(o.Targets, st)
				} else {
					o.Stops = append(o.Stops, st)
				}
			}
		} else {
			o.CloseAfter = now.UTC()
			o.CloseRequest = req
		}
		o.ID = id
		e = saveOrder(tx, o, true)
		return result(map[string]any{"id": id, "action": op, "effective_after": now.UTC(), "status": "accepted"}), e
	}
	return bad(), nil
}
func placementReceipt(data map[string]any, source string) v1.ToolResult {
	data["price_source"] = source
	return v1.ToolResult{Status: "ok", Count: 1, Data: data, SourceURLs: []string{source}}
}

func (o Order) priceSource(i Instrument) string {
	if o.QuoteVenue == krakenVenue {
		return o.quickSource()
	}
	if i.ISIN != "" {
		return i.stockSource()
	}
	return CryptoSource
}

func saveOrder(tx *sql.Tx, o Order, active bool) error {
	b, e := json.Marshal(o)
	if e != nil {
		return e
	}
	_, e = tx.Exec("UPDATE paper_orders SET detail=?,active=? WHERE id=?", string(b), active, o.ID)
	return e
}
