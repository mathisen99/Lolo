package state

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Count admitted mentions before any queue feedback, progress or provider work.
// Identities are network-scoped HMACs of the complete verified IRC mask.
const guardSchema = `
CREATE TABLE IF NOT EXISTS guard_intake(network TEXT,person TEXT,room TEXT,msg TEXT,at INTEGER NOT NULL,PRIMARY KEY(network,room,msg));
CREATE INDEX IF NOT EXISTS guard_actor_window ON guard_intake(network,person,at);
CREATE INDEX IF NOT EXISTS guard_room_window ON guard_intake(network,room,at);
CREATE TABLE IF NOT EXISTS guard_turns(network TEXT,person TEXT,room TEXT,request TEXT NOT NULL,replied INTEGER NOT NULL,consumed INTEGER NOT NULL,turns INTEGER NOT NULL,streak INTEGER NOT NULL,PRIMARY KEY(network,person,room));
CREATE TABLE IF NOT EXISTS guard_pauses(network TEXT,subject TEXT,label TEXT NOT NULL,reason TEXT NOT NULL,until_ms INTEGER NOT NULL,PRIMARY KEY(network,subject));
PRAGMA user_version=9;`

// Additive, transient gateway state. The v10 dashboard and earlier gateways
// can continue to use the shared database during a rolling update.
const exchangeSchema = `
CREATE TABLE IF NOT EXISTS guard_exchanges (
 id INTEGER PRIMARY KEY, network TEXT NOT NULL, person TEXT NOT NULL, room TEXT NOT NULL,
 request TEXT NOT NULL, replied INTEGER NOT NULL, followed INTEGER,
 UNIQUE(network,person,room,request)
);
CREATE INDEX IF NOT EXISTS guard_exchange_order ON guard_exchanges(network,person,room,id);
CREATE INDEX IF NOT EXISTS guard_exchange_expiry ON guard_exchanges(replied);`

const fastLoopWindow = 10 * time.Minute
const slowLoopWindow = 30 * time.Minute

const burstPerMinute = 12
const burstPerQuarterHour = 24
const actorQuiet = 30 * time.Minute
const roomQuiet = 2 * time.Minute

type Admission struct {
	Allowed, Tripped, Room bool
	Reason                 string
	Pairs                  int
	Span                   time.Duration
}

// Resolve the exception from the full identity that currently holds the owner
// role. This also handles existing pauses after an upgrade or owner rebind.
func (s *Store) ownerGuardSubject(db queryer) (string, error) {
	var mask string
	err := db.QueryRow("SELECT mask FROM users WHERE network=? AND role='owner'", s.Network).Scan(&mask)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return "user/" + s.MemoryPerson("reply-protection", mask), nil
}

const activeGuardPause = `network=? AND until_ms>? AND NOT (subject=? AND reason='reciprocal_replies')`

func (s *Store) AdmitMention(mask, room, msg string, now time.Time) (Admission, error) {
	tx, err := s.Begin()
	if err != nil {
		return Admission{}, err
	}
	defer tx.Rollback()
	person := s.MemoryPerson("reply-protection", mask)
	actor, channel := "user/"+person, "room/"+room
	at := now.UnixMilli()
	var existing bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM guard_intake WHERE network=? AND room=? AND msg=?)", s.Network, room, msg).Scan(&existing); err != nil {
		return Admission{}, err
	}
	if existing {
		return Admission{Reason: "duplicate_message"}, nil
	}
	owner, err := s.ownerGuardSubject(tx)
	if err != nil {
		return Admission{}, err
	}
	var subject, reason string
	err = tx.QueryRow("SELECT subject,reason FROM guard_pauses WHERE "+activeGuardPause+" AND subject IN (?,?) ORDER BY subject DESC LIMIT 1", s.Network, at, owner, actor, channel).Scan(&subject, &reason)
	if err == nil {
		if subject == actor && reason == "mention_burst" {
			if _, err = tx.Exec("UPDATE guard_pauses SET until_ms=? WHERE network=? AND subject=?", now.Add(actorQuiet).UnixMilli(), s.Network, actor); err != nil {
				return Admission{}, err
			}
		}
		return Admission{Reason: reason, Room: subject == channel}, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Admission{}, err
	}
	var minute, quarter, roomCount int
	err = tx.QueryRow("SELECT count(CASE WHEN at>? THEN 1 END),count(*) FROM guard_intake WHERE network=? AND person=? AND at>?", now.Add(-time.Minute).UnixMilli(), s.Network, person, now.Add(-15*time.Minute).UnixMilli()).Scan(&minute, &quarter)
	if err != nil {
		return Admission{}, err
	}
	err = tx.QueryRow("SELECT count(*) FROM guard_intake WHERE network=? AND room=? AND at>?", s.Network, room, now.Add(-2*time.Minute).UnixMilli()).Scan(&roomCount)
	if err != nil {
		return Admission{}, err
	}
	result := Admission{Allowed: true}
	if actor != owner {
		result.Pairs, result.Span, err = s.advanceReciprocal(tx, person, mask, room, now)
		if err != nil {
			return Admission{}, err
		}
	}
	switch {
	case result.Pairs > 0:
		reason = "reciprocal_replies"
	case minute >= burstPerMinute || quarter >= burstPerQuarterHour:
		reason = "mention_burst"
	case roomCount >= 24:
		reason = "channel_burst"
		result.Room = true
	default:
		_, err = tx.Exec("INSERT INTO guard_intake VALUES(?,?,?,?,?)", s.Network, person, room, msg, at)
		if err != nil {
			return Admission{}, err
		}
		return result, tx.Commit()
	}
	label, _, _ := strings.Cut(mask, "!")
	subject = actor
	until := now.Add(actorQuiet)
	if result.Room {
		subject, label, until = channel, room, now.Add(roomQuiet)
	}
	_, err = tx.Exec("INSERT INTO guard_pauses VALUES(?,?,?,?,?) ON CONFLICT(network,subject) DO UPDATE SET label=excluded.label,reason=excluded.reason,until_ms=excluded.until_ms", s.Network, subject, label, reason, until.UnixMilli())
	if err != nil {
		return Admission{}, err
	}
	if !result.Room {
		if _, err = tx.Exec("DELETE FROM guard_exchanges WHERE network=? AND person=?", s.Network, person); err != nil {
			return Admission{}, err
		}
	}
	result.Allowed, result.Tripped, result.Reason = false, true, reason
	return result, tx.Commit()
}

// Each row ties one actual delivery to at most one returning mention. NULL is
// an unanswered delivery. Zero marks a break in alternation. Both cut the chain.
func (s *Store) advanceReciprocal(tx *sql.Tx, person, mask, room string, now time.Time) (int, time.Duration, error) {
	var id, replied int64
	var followed sql.NullInt64
	err := tx.QueryRow(`SELECT id,replied,followed FROM guard_exchanges
		WHERE network=? AND person=? AND room=? ORDER BY id DESC LIMIT 1`, s.Network, person, room).Scan(&id, &replied, &followed)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	at := now.UnixMilli()
	if followed.Valid || replied < now.Add(-fastLoopWindow).UnixMilli() || replied > at {
		_, err = tx.Exec("UPDATE guard_exchanges SET followed=0 WHERE id=? AND followed IS NOT 0", id)
		return 0, 0, err
	}
	if _, err = tx.Exec("UPDATE guard_exchanges SET followed=? WHERE id=?", at, id); err != nil {
		return 0, 0, err
	}

	// Count whole pairs only, starting after the most recent other speaker and
	// the most recent break. The fast and slow windows bound the entire chain.
	slowStart := now.Add(-slowLoopWindow).UnixMilli()
	var lastOther int64
	err = tx.QueryRow(`SELECT COALESCE(MAX(at),0) FROM memory WHERE network=? AND room=?
		AND at BETWEEN ? AND ? AND person NOT IN ('bot',?)`, s.Network, room, slowStart, at, s.MemoryPerson(room, mask)).Scan(&lastOther)
	if err != nil {
		return 0, 0, err
	}
	var fast, slow int
	var firstFast, firstSlow sql.NullInt64
	fastStart := now.Add(-fastLoopWindow).UnixMilli()
	err = tx.QueryRow(`WITH chain AS (
		SELECT id,replied,followed FROM guard_exchanges WHERE network=? AND person=? AND room=? AND replied BETWEEN ? AND ?
	)
	SELECT count(*) FILTER (WHERE replied>=?), min(replied) FILTER (WHERE replied>=?), count(*), min(replied)
	FROM chain WHERE followed>0 AND id>(SELECT coalesce(max(id),0) FROM chain WHERE followed IS NULL OR followed=0)`,
		s.Network, person, room, max(slowStart, lastOther+1), at, fastStart, fastStart).Scan(&fast, &firstFast, &slow, &firstSlow)
	if err != nil {
		return 0, 0, err
	}
	if fast >= 6 {
		return fast, time.Duration(at-firstFast.Int64) * time.Millisecond, nil
	}
	if slow >= 12 {
		return slow, time.Duration(at-firstSlow.Int64) * time.Millisecond, nil
	}
	return 0, 0, nil
}

// ReplyPaused checks eligibility for a directed reply without admitting a
// mention or extending an existing pause.
func (s *Store) ReplyPaused(mask, room string, now time.Time) (bool, error) {
	owner, err := s.ownerGuardSubject(s.DB)
	if err != nil {
		return false, err
	}
	var paused bool
	err = s.QueryRow("SELECT EXISTS(SELECT 1 FROM guard_pauses WHERE "+activeGuardPause+" AND subject IN (?,?))", s.Network, now.UnixMilli(), owner, "user/"+s.MemoryPerson("reply-protection", mask), "room/"+room).Scan(&paused)
	return paused, err
}

func (s *Store) DeliveredTo(mask, room, request string, now time.Time) error {
	_, err := s.Exec(`INSERT INTO guard_exchanges(network,person,room,request,replied) VALUES(?,?,?,?,?) ON CONFLICT(network,person,room,request) DO NOTHING`, s.Network, s.MemoryPerson("reply-protection", mask), room, request, now.UnixMilli())
	return err
}

type ReplyPause struct {
	Target, Reason string
	QuietUntil     time.Time
}

func (s *Store) ReplyPauses(actor string, now time.Time) ([]ReplyPause, error) {
	r, err := s.Role(actor)
	if err != nil {
		return nil, err
	}
	if r != "admin" && r != "owner" {
		return nil, ErrDenied
	}
	owner, err := s.ownerGuardSubject(s.DB)
	if err != nil {
		return nil, err
	}
	rows, err := s.Query("SELECT label,reason,until_ms FROM guard_pauses WHERE "+activeGuardPause+" ORDER BY until_ms DESC LIMIT 100", s.Network, now.UnixMilli(), owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReplyPause
	for rows.Next() {
		var p ReplyPause
		var until int64
		if err = rows.Scan(&p.Target, &p.Reason, &until); err != nil {
			return nil, err
		}
		p.QuietUntil = time.UnixMilli(until).UTC()
		out = append(out, p)
	}
	return out, rows.Err()
}
func (s *Store) ClearReplyPause(actor Actor, mask string) error {
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	role, err := role(tx, s.Network, actor.Mask)
	if err != nil {
		return err
	}
	if role != "admin" && role != "owner" {
		return ErrDenied
	}
	person := s.MemoryPerson("reply-protection", mask)
	result, err := tx.Exec("DELETE FROM guard_pauses WHERE network=? AND subject=?", s.Network, "user/"+person)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	for _, table := range []string{"guard_intake", "guard_turns", "guard_exchanges"} {
		if _, err = tx.Exec("DELETE FROM "+table+" WHERE network=? AND person=?", s.Network, person); err != nil {
			return err
		}
	}
	nick, _, _ := strings.Cut(mask, "!")
	if err = s.audit(tx, actor, "reply_protection.clear", "Temporary reply pause cleared", nick); err != nil {
		return err
	}
	return tx.Commit()
}
