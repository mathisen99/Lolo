package state

import (
	"database/sql"
	"time"
)

const tradingSchema = `
CREATE TABLE IF NOT EXISTS paper_recoveries(network TEXT NOT NULL,room TEXT NOT NULL,account TEXT NOT NULL,kept INTEGER NOT NULL,retired INTEGER NOT NULL,PRIMARY KEY(network,room,account,kept,retired));
CREATE TABLE IF NOT EXISTS paper_identities(network TEXT NOT NULL,room TEXT NOT NULL,person TEXT NOT NULL,account TEXT NOT NULL,live_mask TEXT NOT NULL,PRIMARY KEY(network,room,person),UNIQUE(network,room,account));
CREATE TABLE IF NOT EXISTS paper_members(network TEXT, room TEXT, person TEXT, nick TEXT NOT NULL, PRIMARY KEY(network,room,person));
CREATE TABLE IF NOT EXISTS paper_accounts(id INTEGER PRIMARY KEY, network TEXT NOT NULL, room TEXT NOT NULL, person TEXT NOT NULL, nick TEXT NOT NULL, week INTEGER NOT NULL, cash INTEGER NOT NULL CHECK(typeof(cash)='integer' AND cash>=0), practice INTEGER NOT NULL DEFAULT 0, UNIQUE(network,room,person,week));
CREATE TABLE IF NOT EXISTS paper_orders(id INTEGER PRIMARY KEY, account INTEGER NOT NULL REFERENCES paper_accounts(id), origin TEXT NOT NULL, asset TEXT NOT NULL, active INTEGER NOT NULL, detail TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS paper_account_orders ON paper_orders(account,active);
CREATE INDEX IF NOT EXISTS paper_order_placements ON paper_orders(account,rtrim(json_extract(detail,'$.Accepted'),'Z'));
CREATE INDEX IF NOT EXISTS paper_active ON paper_orders(active,asset,account);
CREATE TABLE IF NOT EXISTS paper_receipts(network TEXT,room TEXT,person TEXT,request TEXT,args TEXT,result TEXT NOT NULL,created INTEGER NOT NULL,PRIMARY KEY(network,room,person,request,args));
CREATE TABLE IF NOT EXISTS paper_notices(id INTEGER PRIMARY KEY,network TEXT,room TEXT,person TEXT NOT NULL,operation TEXT NOT NULL,body TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS paper_weeks(network TEXT,room TEXT,week INTEGER,finished INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(network,room,week));
CREATE TABLE IF NOT EXISTS paper_scores(account INTEGER NOT NULL REFERENCES paper_accounts(id), week INTEGER NOT NULL, nick TEXT NOT NULL, opening INTEGER NOT NULL, closing INTEGER, eligible INTEGER NOT NULL, PRIMARY KEY(account,week));
CREATE INDEX IF NOT EXISTS paper_account_weeks ON paper_accounts(network,week,room);
CREATE INDEX IF NOT EXISTS paper_unfinished_weeks ON paper_weeks(network,week) WHERE finished=0;
INSERT OR IGNORE INTO paper_scores(account,week,nick,opening,closing,eligible)
 SELECT a.id,a.week,a.nick,1000000,a.cash,a.practice=0 FROM paper_accounts a JOIN paper_weeks w USING(network,room,week) WHERE w.finished=1;
CREATE TABLE IF NOT EXISTS paper_prices(asset TEXT, at INTEGER, price INTEGER NOT NULL, venue TEXT NOT NULL, currency TEXT NOT NULL, PRIMARY KEY(asset,venue,currency,at));
CREATE INDEX IF NOT EXISTS paper_price_time ON paper_prices(at);
CREATE TABLE IF NOT EXISTS paper_reports(network TEXT,file TEXT,PRIMARY KEY(network,file));
CREATE TABLE IF NOT EXISTS paper_credits(day TEXT PRIMARY KEY, used INTEGER NOT NULL);`

// Trading outcomes are written in the transaction that moves the player's stake.
func (s *Store) TradingEvent(tx *sql.Tx, at time.Time, room, request, status string) error {
	// Preserve the original IRC spelling even when the network folds brackets in room keys.
	if err := tx.QueryRow("SELECT coalesce((SELECT channel FROM billing_requests WHERE network=? AND id=?),?)", s.Network, request, room).Scan(&room); err != nil {
		return err
	}
	return insert(tx, Event{Time: at.UnixMilli(), Level: "INFO", Run: s.Run, Channel: room, RequestID: request, Component: "ai", Name: "ai.trade", Tool: "trading_game", Summary: "Paper trade updated", Outcome: status})
}

func (s *Store) pruneTrading(now time.Time) error {
	for _, q := range []struct {
		statement string
		cutoff    any
	}{
		{"DELETE FROM paper_prices WHERE at<?", now.AddDate(0, 0, -30).UnixNano()},
		{"DELETE FROM paper_receipts WHERE created<?", now.AddDate(0, 0, -7).Unix()},
		{"DELETE FROM paper_reports WHERE file GLOB 'NordicEquity-posttrade-*' AND file<?", "NordicEquity-posttrade-" + now.AddDate(0, 0, -7).UTC().Format(time.DateOnly)},
		{"DELETE FROM paper_reports WHERE file GLOB 'DGAT-posttrade-*' AND file<?", "DGAT-posttrade-" + now.AddDate(0, 0, -7).UTC().Format(time.DateOnly)},
		{"DELETE FROM paper_credits WHERE day<?", now.AddDate(0, 0, -2).UTC().Format(time.DateOnly)},
	} {
		if _, err := s.Exec(q.statement, q.cutoff); err != nil {
			return err
		}
	}
	return nil
}
