package state

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	v1 "lolo.local/contracts/v1"
)

type FeedNotice struct {
	FeedAlert
	Watch                     int64
	Revision                  int64
	Checked                   int64 // Source observation time in Unix milliseconds.
	Room, Name, Owner, Source string
	Ranked                    bool
}

const activeFeedAlerts = ` FROM feed_pending p JOIN feed_watches w ON w.id=p.watch JOIN feed_sources s USING(network,source)
WHERE w.network=? AND w.paused=0 AND s.due>? AND w.checked=s.checked AND s.error=''
AND (w.source<>? OR json_extract(p.item,'$.Score')>=?)
AND NOT EXISTS(SELECT 1 FROM feed_delivery d WHERE d.network=w.network AND d.room=w.room AND d.event=p.event)`

func (s *Store) FeedNotices(rooms []string, now time.Time) ([]FeedNotice, error) {
	roomList, _ := json.Marshal(rooms)
	rows, e := s.Query(`SELECT w.id,w.revision,w.room,w.owner,w.source,w.ranked,s.checked,json_extract(s.snapshot,'$.Name'),p.event,p.item`+activeFeedAlerts+" AND w.room IN (SELECT value FROM json_each(?)) ORDER BY w.id,json_extract(p.item,'$.Position') LIMIT 100", s.Network, now.UnixMilli(), v1.HackerNewsTop, hackerNewsMinPoints, string(roomList))
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []FeedNotice
	for rows.Next() {
		var a FeedNotice
		var raw string
		if e := rows.Scan(&a.Watch, &a.Revision, &a.Room, &a.Owner, &a.Source, &a.Ranked, &a.Checked, &a.Name, &a.Event, &raw); e != nil {
			return nil, e
		}
		if e := json.Unmarshal([]byte(raw), &a.Item); e != nil {
			return nil, e
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// An interrupted write keeps the uncertain receipt. A confirmed zero-byte
// failure releases it so a later eligible snapshot can retry.
func (s *Store) ClaimFeed(a FeedNotice, now time.Time) (bool, error) {
	raw, _ := json.Marshal(a.Item)
	r, e := s.Exec(`INSERT OR IGNORE INTO feed_delivery SELECT w.network,w.room,p.event,'uncertain',?`+activeFeedAlerts+" AND w.id=? AND w.revision=? AND p.event=? AND p.item=?", now.UnixMilli(), s.Network, now.UnixMilli(), v1.HackerNewsTop, hackerNewsMinPoints, a.Watch, a.Revision, a.Event, string(raw))
	if e != nil {
		return false, e
	}
	n, e := r.RowsAffected()
	return n == 1, e
}
func (s *Store) ReleaseFeed(a FeedNotice) error {
	_, e := s.Exec("DELETE FROM feed_delivery WHERE network=? AND room=? AND event=? AND state='uncertain'", s.Network, a.Room, a.Event)
	return e
}
func (s *Store) FeedWritten(a FeedNotice, now time.Time) error {
	tx, e := s.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.Exec("UPDATE feed_delivery SET state='sent',at=? WHERE network=? AND room=? AND event=?", now.UnixMilli(), s.Network, a.Room, a.Event); e != nil {
		return e
	}
	if _, e = tx.Exec("UPDATE feed_watches SET last_alert=? WHERE network=? AND id=?", now.UnixMilli(), s.Network, a.Watch); e != nil {
		return e
	}
	return tx.Commit()
}

type FeedArticle struct{ Event, Title, Summary string }

func (s *Store) FeedArticle(id, url, room string) (event string, delivered bool, err error) {
	err = s.QueryRow(`SELECT a.event, EXISTS(SELECT 1 FROM feed_delivery d WHERE d.network=a.network AND d.room=? AND d.event=a.event)
	FROM feed_articles a WHERE a.network=? AND (a.source_id=? OR a.url=?) ORDER BY source_id=? DESC LIMIT 1`, room, s.Network, id, url, id).Scan(&event, &delivered)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}
func (s *Store) RecentFeedArticles(since time.Time) ([]FeedArticle, error) {
	rows, e := s.Query("SELECT event,title,summary FROM feed_articles WHERE network=? AND at>=? ORDER BY at DESC,rowid DESC LIMIT 200", s.Network, since.UnixMilli())
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []FeedArticle
	for rows.Next() {
		var a FeedArticle
		if e := rows.Scan(&a.Event, &a.Title, &a.Summary); e != nil {
			return nil, e
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
func (s *Store) RememberFeedArticle(id, url string, a FeedArticle, now time.Time) error {
	_, e := s.Exec("INSERT OR IGNORE INTO feed_articles VALUES(?,?,?,?,?,?,?)", s.Network, id, url, a.Event, a.Title, a.Summary, now.UnixMilli())
	return e
}
func (s *Store) FeedDecision(key string) (match, known bool, err error) {
	err = s.QueryRow("SELECT matched FROM feed_decisions WHERE network=? AND key=?", s.Network, key).Scan(&match)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	return match, err == nil, err
}
func (s *Store) RememberFeedDecision(key string, matched bool) error {
	_, e := s.Exec("INSERT OR IGNORE INTO feed_decisions VALUES(?,?,?)", s.Network, key, matched)
	return e
}
func (s *Store) ReserveFeedTokens(day string, input, output, maxInput, maxOutput int64) (bool, error) {
	if input > maxInput || output > maxOutput {
		return false, nil
	}
	r, e := s.Exec(`INSERT INTO feed_budget VALUES(?,?,?,?) ON CONFLICT(network,day) DO UPDATE SET input=input+excluded.input,output=output+excluded.output WHERE input+excluded.input<=? AND output+excluded.output<=?`, s.Network, day, input, output, maxInput, maxOutput)
	if e != nil {
		return false, e
	}
	n, e := r.RowsAffected()
	return n == 1, e
}
func (s *Store) SettleFeedTokens(day string, deltaIn, deltaOut int64) error {
	_, e := s.Exec("UPDATE feed_budget SET input=input+?,output=output+? WHERE network=? AND day=?", deltaIn, deltaOut, s.Network, day)
	return e
}

func (s *Store) FeedCooling(now time.Time) (bool, error) {
	var cooling bool
	err := s.QueryRow("SELECT EXISTS(SELECT 1 FROM feed_cooldown WHERE network=? AND until>?)", s.Network, now.UnixMilli()).Scan(&cooling)
	return cooling, err
}
func (s *Store) CoolFeedClassifier(until time.Time) error {
	_, err := s.Exec("INSERT INTO feed_cooldown VALUES(?,?) ON CONFLICT(network) DO UPDATE SET until=excluded.until", s.Network, until.UnixMilli())
	return err
}
