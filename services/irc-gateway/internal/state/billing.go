package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/billing"
)

const billingSchema = `
CREATE TABLE IF NOT EXISTS billing_start (id INTEGER PRIMARY KEY CHECK(id=1), since INTEGER NOT NULL);
INSERT OR IGNORE INTO billing_start VALUES(1,unixepoch()*1000);
CREATE TABLE IF NOT EXISTS billing_requests (id TEXT PRIMARY KEY,network TEXT NOT NULL,person TEXT NOT NULL,nick TEXT NOT NULL,channel TEXT NOT NULL,run TEXT NOT NULL,at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS billing_person ON billing_requests(network,person,at);
CREATE TABLE IF NOT EXISTS billing_calls (
 request TEXT NOT NULL REFERENCES billing_requests(id), id TEXT NOT NULL, kind TEXT NOT NULL, status TEXT NOT NULL,
 units INTEGER NOT NULL DEFAULT 0, duration_ms INTEGER NOT NULL DEFAULT 0, searches INTEGER NOT NULL DEFAULT 0,
 input INTEGER NOT NULL DEFAULT 0, output INTEGER NOT NULL DEFAULT 0, cached INTEGER NOT NULL DEFAULT 0,
 writes INTEGER NOT NULL DEFAULT 0, reasoning INTEGER NOT NULL DEFAULT 0, tokens TEXT NOT NULL DEFAULT '[]',
 nano_usd INTEGER NOT NULL DEFAULT 0, incomplete INTEGER NOT NULL DEFAULT 1, prices TEXT NOT NULL,
 PRIMARY KEY(request,id));
PRAGMA user_version=6;`

const billingTrigger = `CREATE TRIGGER IF NOT EXISTS billing_activity AFTER UPDATE OF status ON billing_calls
 WHEN OLD.status='pending' AND NEW.status<>'pending'
 BEGIN
 INSERT INTO events(ts,level,component,name,summary,run,connection,direction,numeric,channel,detail,duration_ms,outcome,actor,request_id)
 SELECT CAST(unixepoch('subsec')*1000 AS INTEGER),CASE WHEN NEW.incomplete THEN 'WARN' ELSE 'INFO' END,
 'ai','ai.spending',NEW.kind,r.run,'','','',r.channel,
 printf('agent=%s model=%s effort=%s | List USD %d.%09d | input=%d cached=%d writes=%d output=%d reasoning=%d billable_searches=%d units=%d unresolved=%d',NEW.agent,coalesce(json_extract(NEW.tokens,'$[0].Model'),NEW.requested_model),NEW.effort,NEW.nano_usd/1000000000,NEW.nano_usd%1000000000,NEW.input,NEW.cached,NEW.writes,NEW.output,NEW.reasoning,NEW.searches,NEW.units,NEW.incomplete),
 NEW.duration_ms,NEW.status,r.nick,r.id FROM billing_requests r WHERE r.id=NEW.request ;
 END;`

func (s *Store) BillRequest(id, mask, channel string, at time.Time) error {
	return s.BillMention(id, mask, channel, at, "", "")
}

func (s *Store) BillMention(id, mask, channel string, at time.Time, room, msg string) error {
	return s.BillChannelMention(id, mask, channel, at, room, msg, 0)
}

var ErrDailyRequestLimit = errors.New("daily public request limit reached")

// Count non-owner channel requests under the same writer lock as admission.
// Background jobs have separate budgets and an empty channel.
func (s *Store) BillChannelMention(id, mask, channel string, at time.Time, room, msg string, daily int) error {
	if id == "" || mask == "" {
		return errors.New("missing usage identity")
	}
	nick, _, ok := strings.Cut(mask, "!")
	if !ok || nick == "" {
		return errors.New("invalid usage identity")
	}
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if daily > 0 && channel != "" {
		var owner string
		if err = tx.QueryRow("SELECT coalesce((SELECT mask FROM users WHERE network=? AND role='owner'),'')", s.Network).Scan(&owner); err != nil {
			return err
		}
		if owner != mask {
			start := at.UTC().Truncate(24 * time.Hour)
			var count int
			if err = tx.QueryRow(`SELECT count(*) FROM billing_requests WHERE network=? AND at>=? AND at<? AND channel<>'' AND person<>?`,
				s.Network, start.UnixMilli(), start.Add(24*time.Hour).UnixMilli(), s.MemoryPerson("billing", owner)).Scan(&count); err != nil {
				return err
			}
			if count >= daily {
				return ErrDailyRequestLimit
			}
		}
	}
	if _, err = tx.Exec("INSERT INTO billing_requests VALUES(?,?,?,?,?,?,?)", id, s.Network, s.MemoryPerson("billing", mask), nick, channel, s.Run, at.UnixMilli()); err != nil {
		return err
	}
	if msg != "" {
		if _, err = tx.Exec(`INSERT INTO task_messages SELECT ?,id FROM memory WHERE network=? AND room=? AND msg=? AND person=?`, id, s.Network, room, msg, s.MemoryPerson(room, mask)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) Meter(e v1.MeterEvent) error {
	if e.ID == "" || len(e.ID) > 200 || len(e.RequestID) > 128 || e.RequestID == "" || len(e.Kind) > 64 || e.Kind == "" {
		return errors.New("invalid usage key")
	}
	if e.Phase == "begin" {
		return s.beginMeter(e, billing.PriceVersion)
	}
	if e.Phase != "finish" || (e.Status != "measured" && e.Status != "rejected" && e.Status != "unknown") || e.Searches < 0 || e.Searches > 10000 || e.Units < 0 || e.DurationMS < 0 || len(e.Tokens) > 3 {
		return errors.New("invalid usage settlement")
	}
	var in, out, cache, write, reason int64
	cost := e.Searches * billing.SearchNanoUSD
	incomplete := e.Incomplete || e.Status == "unknown"
	var components []pricedTokens
	for _, t := range e.Tokens {
		for _, v := range []int64{t.Input, t.Output, t.Cached, t.Write30m, t.Write12h, t.Reasoning, t.TextInput, t.ImageInput} {
			if v < 0 || v > 10_000_000 {
				return errors.New("invalid token count")
			}
		}
		amount, known := billing.Tokens(t)
		components = append(components, pricedTokens{TokenMeter: t, NanoUSD: amount, Known: known})
		cost += amount
		incomplete = incomplete || !known
		in += t.Input
		out += t.Output
		cache += t.Cached
		write += t.Write30m + t.Write12h
		reason += t.Reasoning
	}
	tokens, err := json.Marshal(components)
	if err != nil {
		return err
	}
	res, err := s.Exec(`UPDATE billing_calls SET status=?,units=?,duration_ms=?,searches=?,input=?,output=?,cached=?,writes=?,reasoning=?,tokens=?,nano_usd=?,incomplete=? WHERE request=? AND id=? AND kind=? AND status='pending'`, e.Status, e.Units, e.DurationMS, e.Searches, in, out, cache, write, reason, string(tokens), cost, incomplete, e.RequestID, e.ID, e.Kind)
	if err != nil {
		return err
	}
	if e.Status == "rejected" && e.Agent != "" {
		return s.releaseRejected(e.RequestID)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var exists int
		return s.QueryRow("SELECT 1 FROM billing_calls WHERE request=? AND id=? AND kind=? AND status<>'pending'", e.RequestID, e.ID, e.Kind).Scan(&exists)
	}
	return nil
}

type pricedTokens struct {
	v1.TokenMeter
	NanoUSD int64
	Known   bool
}
type ModelUsage struct {
	Model                                                                               string
	Input, Output, Reasoning, Cached, Writes30m, Writes12h, TextImagePrompt, ImageInput int64
	TokenListUSD                                                                        string
}
type UsageGroup struct {
	Rejected, Pending                                                                                     int64
	Activity                                                                                              string `json:"activity"`
	Calls, Units, DurationMS, BillableSearches, Input, Output, Cached, CacheWrites, Reasoning, Unresolved int64
	ListUSD                                                                                               string
}
type PersonUsage struct {
	Nick                                string
	Requests, Input, Output, Unresolved int64
	KnownListUSD                        string
}
type UsageReport struct {
	HighestSpendIdentities                        []PersonUsage
	IdentityCount                                 int64
	TrackingSince                                 string
	Requests                                      int64
	KnownListUSD                                  string
	BillableSearchFeeUSD                          string
	Input, Output, Cached, CacheWrites, Reasoning int64
	Models                                        []ModelUsage
	Unresolved                                    int64
	Activities                                    []UsageGroup
}

func (s *Store) Spending(mask string, from, to time.Time, exclude string, latest bool) (UsageReport, error) {
	var result UsageReport
	person := ""
	if mask != "" {
		person = s.MemoryPerson("billing", mask)
	}
	tx, err := s.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	var start int64
	if err = tx.QueryRow("SELECT since FROM billing_start WHERE id=1").Scan(&start); err != nil {
		return result, err
	}
	result.TrackingSince = time.UnixMilli(start).UTC().Format(time.RFC3339)
	filter := " FROM billing_calls c JOIN billing_requests r ON r.id=c.request WHERE r.network=? AND (?='' OR r.person=?) AND r.at>=? AND r.at<? AND r.id<>?"
	args := []any{s.Network, person, person, from.UnixMilli(), to.UnixMilli(), exclude}
	if latest {
		var requestID string
		err = tx.QueryRow("SELECT r.id"+filter+" ORDER BY r.at DESC,r.id DESC LIMIT 1", args...).Scan(&requestID)
		if err != nil && err != sql.ErrNoRows {
			return result, err
		}
		filter += " AND r.id=?"
		args = append(args, requestID)
	}
	if err = tx.QueryRow("SELECT count(distinct r.id)"+filter, args...).Scan(&result.Requests); err != nil {
		return result, err
	}
	rows, err := tx.Query("SELECT c.kind,count(*),sum(units),sum(duration_ms),sum(searches),sum(input),sum(output),sum(cached),sum(writes),sum(reasoning),sum(incomplete),sum(nano_usd),sum(status='rejected'),sum(status='pending')"+filter+" GROUP BY c.kind ORDER BY sum(nano_usd) DESC,c.kind", args...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	var total, searches int64
	for rows.Next() {
		var g UsageGroup
		var cost int64
		if err = rows.Scan(&g.Activity, &g.Calls, &g.Units, &g.DurationMS, &g.BillableSearches, &g.Input, &g.Output, &g.Cached, &g.CacheWrites, &g.Reasoning, &g.Unresolved, &cost, &g.Rejected, &g.Pending); err != nil {
			return result, err
		}
		g.ListUSD = billing.USD(cost)
		total += cost
		result.Input += g.Input
		result.Output += g.Output
		result.Cached += g.Cached
		result.CacheWrites += g.CacheWrites
		result.Reasoning += g.Reasoning
		searches += g.BillableSearches
		result.Unresolved += g.Unresolved
		result.Activities = append(result.Activities, g)
	}
	result.KnownListUSD = billing.USD(total)
	if err := rows.Err(); err != nil {
		return result, err
	}
	result.BillableSearchFeeUSD = billing.USD(searches * billing.SearchNanoUSD)
	// Read the price recorded at settlement, so future rate changes cannot reprice history.
	modelFilter := strings.Replace(filter, " WHERE", " JOIN json_each(c.tokens) AS j ON j.type='object' WHERE", 1)
	models, err := tx.Query(`SELECT j.value->>'Model',sum(j.value->>'Input'),sum(j.value->>'Output'),sum(j.value->>'Reasoning'),sum(j.value->>'Cached'),sum(j.value->>'Write30m'),sum(j.value->>'Write12h'),sum(j.value->>'TextInput'),sum(j.value->>'ImageInput'),sum(j.value->>'NanoUSD')`+modelFilter+" GROUP BY j.value->>'Model' ORDER BY sum(j.value->>'NanoUSD') DESC", args...)
	if err != nil {
		return result, err
	}
	defer models.Close()
	for models.Next() {
		var m ModelUsage
		var cost int64
		if err = models.Scan(&m.Model, &m.Input, &m.Output, &m.Reasoning, &m.Cached, &m.Writes30m, &m.Writes12h, &m.TextImagePrompt, &m.ImageInput, &cost); err != nil {
			return result, err
		}
		m.TokenListUSD = billing.USD(cost)
		result.Models = append(result.Models, m)
	}
	if err = models.Err(); err != nil {
		return result, err
	}
	if mask == "" {
		// Each row is one verified identity, even when two people used the same nick.
		people, err := tx.Query("SELECT min(r.nick),count(distinct r.id),sum(input),sum(output),sum(incomplete),sum(nano_usd),count(*) over()"+filter+" GROUP BY r.person ORDER BY sum(nano_usd) DESC,min(r.nick),r.person LIMIT 20", args...)
		if err != nil {
			return result, err
		}
		defer people.Close()
		for people.Next() {
			var user PersonUsage
			var cost int64
			if err = people.Scan(&user.Nick, &user.Requests, &user.Input, &user.Output, &user.Unresolved, &cost, &result.IdentityCount); err != nil {
				return result, err
			}
			user.KnownListUSD = billing.USD(cost)
			result.HighestSpendIdentities = append(result.HighestSpendIdentities, user)
		}
		if err = people.Err(); err != nil {
			return result, err
		}
	}
	return result, nil
}
