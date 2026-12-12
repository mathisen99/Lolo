package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"time"

	v1 "lolo.local/contracts/v1"
)

const feedSchema = `
CREATE TABLE IF NOT EXISTS feed_sources(network TEXT,source TEXT,limit_n INTEGER DEFAULT 0,snapshot TEXT DEFAULT '{}',checked INTEGER DEFAULT 0,due INTEGER DEFAULT 0,failures INTEGER DEFAULT 0,error TEXT DEFAULT '',attempted INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(network,source));
CREATE TABLE IF NOT EXISTS feed_watches(id INTEGER PRIMARY KEY AUTOINCREMENT,network TEXT,source TEXT,room TEXT,ranked INTEGER,cutoff INTEGER,topic TEXT,terms TEXT,hints TEXT,owner TEXT,paused INTEGER DEFAULT 0,revision INTEGER DEFAULT 1,baseline TEXT,checked INTEGER DEFAULT 0,status TEXT DEFAULT '',last_alert INTEGER DEFAULT 0,UNIQUE(network,source,room,ranked,cutoff,topic,terms,hints));
CREATE TABLE IF NOT EXISTS feed_decisions(network TEXT,key TEXT,matched INTEGER,PRIMARY KEY(network,key));
CREATE TABLE IF NOT EXISTS feed_articles(network TEXT,source_id TEXT,url TEXT,event TEXT,title TEXT,summary TEXT,at INTEGER,PRIMARY KEY(network,source_id));
CREATE INDEX IF NOT EXISTS feed_url ON feed_articles(network,url);
CREATE INDEX IF NOT EXISTS feed_recent ON feed_articles(network,at);
CREATE TABLE IF NOT EXISTS feed_pending(watch INTEGER REFERENCES feed_watches(id) ON DELETE CASCADE,event TEXT,item TEXT,PRIMARY KEY(watch,event));
CREATE TABLE IF NOT EXISTS feed_delivery(network TEXT,room TEXT,event TEXT,state TEXT,at INTEGER,PRIMARY KEY(network,room,event));
CREATE TABLE IF NOT EXISTS feed_cooldown(network TEXT PRIMARY KEY,until INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS feed_budget(network TEXT,day TEXT,input INTEGER,output INTEGER,PRIMARY KEY(network,day));`

type FeedWatch struct {
	ID                  int64
	Source, Room        string
	SourceName          string `json:",omitempty"`
	Ranked              bool
	Cutoff              int
	Topic, Terms, Hints string
	Owner               string `json:"-"`
	Paused              bool
	Revision            int64  `json:"-"`
	Baseline            string `json:"-"`
	Evaluated           int64  `json:"-"`
	Checked             int64  // Last successful snapshot. Delivery relies on this timestamp.
	LastAttempt         int64  `json:",omitempty"`
	NextCheck           int64  `json:",omitempty"`
	Failures            int
	Status              string
	LastAlert           int64
	Error               string
}

const hackerNewsMinPoints = 30

func (w FeedWatch) Includes(item v1.FeedItem) bool {
	return item.Position <= w.Cutoff && (w.Source != v1.HackerNewsTop || item.Score >= hackerNewsMinPoints)
}

func (s *Store) FeedWatches(ctx context.Context, source string, id int64) ([]FeedWatch, error) {
	rows, err := s.QueryContext(ctx, `SELECT w.id,w.source,w.room,w.ranked,w.cutoff,w.topic,w.terms,w.hints,w.owner,w.paused,w.revision,w.baseline,w.checked,s.checked,w.status,w.last_alert,s.error,coalesce(json_extract(s.snapshot,'$.Name'),''),
	s.attempted,CASE WHEN w.paused=0 THEN s.due ELSE 0 END,s.failures
	FROM feed_watches w JOIN feed_sources s USING(network,source)
	WHERE w.network=? AND (?='' OR w.source=?) AND (?=0 OR w.id=?) ORDER BY w.id`, s.Network, source, source, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FeedWatch{}
	for rows.Next() {
		var w FeedWatch
		if err := rows.Scan(&w.ID, &w.Source, &w.Room, &w.Ranked, &w.Cutoff, &w.Topic, &w.Terms, &w.Hints, &w.Owner, &w.Paused, &w.Revision, &w.Baseline, &w.Evaluated, &w.Checked, &w.Status, &w.LastAlert, &w.Error, &w.SourceName, &w.LastAttempt, &w.NextCheck, &w.Failures); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// Keep older timeline entries quiet if deletions later move them into view.
func QuietFeedBaseline(w FeedWatch, items []v1.FeedItem, now time.Time) []string {
	baseline := []string{}
	if _, social := v1.ParseSocialSource(w.Source); social {
		baseline = append(baseline, "before/"+strconv.FormatInt(now.Unix(), 10))
	}
	for _, i := range items {
		if w.Includes(i) {
			baseline = append(baseline, i.ID)
		}
	}
	return baseline
}

func (s *Store) SaveFeedWatch(ctx context.Context, w FeedWatch, snap v1.FeedSnapshot, current bool, now time.Time) (int64, error) {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	baseline := []string{}
	if !current {
		baseline = QuietFeedBaseline(w, snap.Items, now)
	}
	raw, _ := json.Marshal(baseline)
	snapshot, _ := json.Marshal(snap)
	// Preserve a larger shared snapshot when adding a narrower watch. A due poll
	// processes the new watch and refreshes the largest active cutoff.
	_, err = tx.Exec(`INSERT INTO feed_sources(network,source,limit_n,snapshot,checked,attempted) VALUES(?,?,?,?,?,?)
	ON CONFLICT(network,source) DO UPDATE SET due=0`, s.Network, w.Source, w.Cutoff, string(snapshot), now.UnixMilli(), now.UnixMilli())
	if err != nil {
		return 0, err
	}
	if w.ID == 0 {
		err = tx.QueryRow(`INSERT INTO feed_watches(network,source,room,ranked,cutoff,topic,terms,hints,owner,baseline) VALUES(?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(network,source,room,ranked,cutoff,topic,terms,hints) DO UPDATE SET id=id RETURNING id`, s.Network, w.Source, w.Room, w.Ranked, w.Cutoff, w.Topic, w.Terms, w.Hints, w.Owner, string(raw)).Scan(&w.ID)
	} else {
		err = tx.QueryRow(`UPDATE feed_watches SET source=?,room=?,ranked=?,cutoff=?,topic=?,terms=?,hints=?,owner=?,baseline=?,revision=revision+1,checked=0,status='' WHERE network=? AND id=? AND revision=? RETURNING id`, w.Source, w.Room, w.Ranked, w.Cutoff, w.Topic, w.Terms, w.Hints, w.Owner, string(raw), s.Network, w.ID, w.Revision).Scan(&w.ID)
		if err == nil {
			_, err = tx.Exec("DELETE FROM feed_pending WHERE watch=?", w.ID)
		}
	}
	if err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	if err = s.QueueNews(ctx, w.Room, w.Source, w.Cutoff, snap.Items, now); err != nil {
		slog.Warn("Could not archive initial feed observation")
	}
	return w.ID, nil
}
func (s *Store) SetFeedState(id int64, action string) error {
	var stmt string
	switch action {
	case "pause":
		stmt = "UPDATE feed_watches SET paused=1,revision=revision+1 WHERE network=? AND id=?"
	case "resume":
		stmt = "UPDATE feed_watches SET paused=0,revision=revision+1,baseline='null',checked=0,status='' WHERE network=? AND id=? AND paused=1"
	case "remove":
		stmt = "DELETE FROM feed_watches WHERE network=? AND id=?"
	default:
		return errors.New("invalid watch operation")
	}
	r, e := s.Exec(stmt, s.Network, id)
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e == nil && n == 0 {
		return sql.ErrNoRows
	}
	return e
}

type FeedSource struct {
	Source                         string
	Limit, PreviousLimit, Failures int
	Snapshot                       v1.FeedSnapshot
}

func (s *Store) DueFeeds(ctx context.Context, now time.Time) ([]FeedSource, error) {
	rows, err := s.QueryContext(ctx, `SELECT s.source,max(w.cutoff),s.limit_n,s.failures,s.snapshot FROM feed_sources s JOIN feed_watches w USING(network,source) WHERE s.network=? AND w.paused=0 AND s.due<=? GROUP BY s.source ORDER BY s.due,s.source`, s.Network, now.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FeedSource
	for rows.Next() {
		var f FeedSource
		var raw string
		if err := rows.Scan(&f.Source, &f.Limit, &f.PreviousLimit, &f.Failures, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &f.Snapshot); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
func (s *Store) FeedFailed(source, status string, now, next time.Time) error {
	_, e := s.Exec("UPDATE feed_sources SET failures=failures+1,error=?,attempted=?,due=? WHERE network=? AND source=?", status, now.UnixMilli(), next.UnixMilli(), s.Network, source)
	return e
}
func (s *Store) FeedFetched(f FeedSource, snap v1.FeedSnapshot, now, next time.Time) error {
	raw, _ := json.Marshal(snap)
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Keep a completed queue current when only validators or check time changed.
	if f.PreviousLimit == f.Limit && slices.Equal(snap.Items, f.Snapshot.Items) {
		if _, err = tx.Exec(`UPDATE feed_watches SET checked=? WHERE network=? AND source=? AND paused=0 AND status='watching' AND checked=(SELECT checked FROM feed_sources WHERE network=? AND source=?)`, now.UnixMilli(), s.Network, f.Source, s.Network, f.Source); err != nil {
			return err
		}
	}
	_, err = tx.Exec("UPDATE feed_sources SET limit_n=?,snapshot=?,checked=?,attempted=?,due=?,failures=0,error='' WHERE network=? AND source=?", f.Limit, string(raw), now.UnixMilli(), now.UnixMilli(), next.UnixMilli(), s.Network, f.Source)
	if err != nil {
		return err
	}
	return tx.Commit()
}

type FeedAlert struct {
	Event string
	Item  v1.FeedItem
}

func (s *Store) ReplaceFeedQueue(w FeedWatch, baseline string, alerts []FeedAlert, status string, at time.Time) error {
	tx, e := s.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	r, e := tx.Exec("UPDATE feed_watches SET checked=?,status=?,baseline=? WHERE network=? AND id=? AND revision=? AND paused=0", at.UnixMilli(), status, baseline, s.Network, w.ID, w.Revision)
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e != nil || n == 0 {
		return e
	}
	if _, e = tx.Exec("DELETE FROM feed_pending WHERE watch=?", w.ID); e != nil {
		return e
	}
	for _, a := range alerts {
		raw, _ := json.Marshal(a.Item)
		if _, e = tx.Exec("INSERT OR IGNORE INTO feed_pending VALUES(?,?,?)", w.ID, a.Event, string(raw)); e != nil {
			return e
		}
	}
	return tx.Commit()
}

// Keep compact event identities for durable delivery deduplication. Only recent
// article text is needed for comparing coverage across publishers.
func (s *Store) pruneFeeds(now time.Time) error {
	if _, err := s.Exec("UPDATE feed_articles SET title='',summary='' WHERE network=? AND at<? AND title<>''", s.Network, now.Add(-7*24*time.Hour).UnixMilli()); err != nil {
		return err
	}
	if _, err := s.Exec("DELETE FROM feed_budget WHERE network=? AND day<?", s.Network, now.UTC().AddDate(0, 0, -1).Format(time.DateOnly)); err != nil {
		return err
	}
	_, err := s.Exec("DELETE FROM feed_sources WHERE network=? AND NOT EXISTS(SELECT 1 FROM feed_watches w WHERE w.network=feed_sources.network AND w.source=feed_sources.source)", s.Network)
	return err
}
