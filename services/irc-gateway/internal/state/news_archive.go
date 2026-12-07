package state

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"lolo.local/contracts/toolspec"
	"net/netip"
	"net/url"
	"strings"
	"time"

	v1 "lolo.local/contracts/v1"
)

const newsSchema = `
CREATE INDEX IF NOT EXISTS news_watch_room ON feed_watches(network,room,source,paused,owner);
CREATE TABLE IF NOT EXISTS news_inbox(id INTEGER PRIMARY KEY,network TEXT NOT NULL,room TEXT NOT NULL,source TEXT NOT NULL,items TEXT NOT NULL,first INTEGER NOT NULL,last INTEGER NOT NULL,UNIQUE(network,room,source,items));
CREATE INDEX IF NOT EXISTS news_inbox_scope ON news_inbox(network,room,id);
CREATE TABLE IF NOT EXISTS news_items(id INTEGER PRIMARY KEY,network TEXT NOT NULL,room TEXT NOT NULL,source TEXT NOT NULL,source_id TEXT NOT NULL,url TEXT NOT NULL,title TEXT NOT NULL,summary TEXT NOT NULL,published INTEGER NOT NULL,first INTEGER NOT NULL,last INTEGER NOT NULL,digest TEXT NOT NULL,UNIQUE(network,room,source,source_id));
CREATE INDEX IF NOT EXISTS news_scope ON news_items(network,room,last DESC,id DESC);
CREATE INDEX IF NOT EXISTS news_digest ON news_items(network,digest);
CREATE VIRTUAL TABLE IF NOT EXISTS news_fts USING fts5(title,summary,content='news_items',content_rowid='id');
CREATE TRIGGER IF NOT EXISTS news_add AFTER INSERT ON news_items BEGIN INSERT INTO news_fts(rowid,title,summary) VALUES(new.id,new.title,new.summary);END;
CREATE TRIGGER IF NOT EXISTS news_delete AFTER DELETE ON news_items BEGIN INSERT INTO news_fts(news_fts,rowid,title,summary) VALUES('delete',old.id,old.title,old.summary);END;
CREATE TRIGGER IF NOT EXISTS news_edit AFTER UPDATE ON news_items WHEN old.digest<>new.digest BEGIN
INSERT INTO news_fts(news_fts,rowid,title,summary) VALUES('delete',old.id,old.title,old.summary);
INSERT INTO news_fts(rowid,title,summary) VALUES(new.id,new.title,new.summary);END;
CREATE TABLE IF NOT EXISTS news_vectors(network TEXT NOT NULL,space TEXT NOT NULL,digest TEXT NOT NULL,model TEXT NOT NULL,dimensions INTEGER NOT NULL,vector BLOB,claim TEXT NOT NULL DEFAULT '',due INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(network,space,digest));
CREATE TABLE IF NOT EXISTS news_embed_usage(id TEXT PRIMARY KEY,network TEXT NOT NULL,day TEXT NOT NULL,kind TEXT NOT NULL,reserved INTEGER NOT NULL,tokens INTEGER,cost_nano INTEGER,status TEXT NOT NULL,at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS news_embed_day ON news_embed_usage(network,day);
`

// A feed can be publicly reachable while its URL contains a private subscription token.
// Persist plain feed URLs only. Article links may also carry simple public article IDs.
func archiveURL(raw string, article bool) string {
	u, e := url.Parse(raw)
	if e != nil || len(raw) > 2048 || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if _, err := netip.ParseAddr(host); err == nil || !strings.Contains(host, ".") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".internal") || (u.Port() != "" && u.Port() != "443" && u.Port() != "80") {
		// Archive only ordinary publisher hostnames. The reader validates DNS again on open.
		return ""
	}
	u.Fragment = ""
	u.Host = strings.ToLower(u.Host)
	values, e := url.ParseQuery(u.RawQuery)
	if e != nil {
		return ""
	}
	for k, v := range values {
		if strings.HasPrefix(strings.ToLower(k), "utm_") || k == "fbclid" || k == "gclid" {
			values.Del(k)
			continue
		}
		if !article && (k == "format" || k == "output" || k == "feed") && len(v) == 1 && (v[0] == "rss" || v[0] == "rss2" || v[0] == "atom" || v[0] == "xml") {
			continue
		}
		if !article || (k != "id" && k != "p" && k != "v" && k != "item") || len(v) != 1 || len(v[0]) > 32 {
			return ""
		}
	}
	u.RawQuery = values.Encode()
	return u.String()
}

func (s *Store) QueueNews(ctx context.Context, room, source string, limit int, items []v1.FeedItem, at time.Time) error {
	// Keep account watches separate from the searchable news archive and its embeddings.
	if _, social := v1.ParseSocialSource(source); social {
		return nil
	}
	if source != v1.HackerNewsTop {
		source = archiveURL(source, false)
	}
	if source == "" || room == "" || limit < 1 {
		return nil
	}
	public := make([]v1.FeedItem, 0, min(len(items), v1.FeedLimit))
	for _, i := range items[:min(len(items), v1.FeedLimit)] {
		if i.Position < 1 || i.Position > limit || i.ID == "" || len(i.ID) > 512 || i.Title == "" || len(i.Title) > 240 || len(i.Summary) > 480 {
			continue
		}
		i.URL = archiveURL(i.URL, true)
		public = append(public, i)
	}
	if len(public) == 0 {
		return nil
	}
	raw, e := json.Marshal(public)
	if e != nil {
		return e
	}
	result, e := s.ExecContext(ctx, `INSERT INTO news_inbox(network,room,source,items,first,last) SELECT ?,?,?,?,?,?
 WHERE EXISTS(SELECT 1 FROM news_inbox WHERE network=? AND room=? AND source=? AND items=?) OR (SELECT count(*) FROM news_inbox WHERE network=? AND room=?)<256
 ON CONFLICT(network,room,source,items) DO UPDATE SET first=min(first,excluded.first),last=max(last,excluded.last)`, s.Network, room, source, string(raw), at.UnixMilli(), at.UnixMilli(), s.Network, room, source, string(raw), s.Network, room)
	if e == nil {
		if n, err := result.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return errors.New("news inbox full")
		}
	}
	return e
}

// A one-off URL can be a private capability even without a query string.
func (s *Store) QueueReadNews(ctx context.Context, room, source string, limit int, items []v1.FeedItem, at time.Time) error {
	if source != v1.HackerNewsTop {
		rows, err := s.QueryContext(ctx, "SELECT DISTINCT owner FROM feed_watches WHERE network=? AND room=? AND source=? AND paused=0", s.Network, room, source)
		if err != nil {
			return err
		}
		var owners []string
		for rows.Next() {
			var owner string
			if err = rows.Scan(&owner); err != nil {
				rows.Close()
				return err
			}
			owners = append(owners, owner)
		}
		rows.Close()
		if err = rows.Err(); err != nil || len(owners) == 0 {
			return err
		}
		policy, err := s.ToolPolicy()
		if err != nil {
			return err
		}
		for _, owner := range owners {
			role, err := s.ChannelRole(owner, room)
			if err != nil {
				return err
			}
			if policy.Allows(role, toolspec.FeedWatches.Name, "create") {
				return s.QueueNews(ctx, room, source, limit, items, at)
			}
		}
		return nil
	}
	return s.QueueNews(ctx, room, source, limit, items, at)
}

func NewsText(title, summary string) string { return strings.TrimSpace(title + "\n" + summary) }
func (s *Store) ImportNews(ctx context.Context) (bool, error) {
	var ready bool
	if err := s.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM news_inbox WHERE network=?)", s.Network).Scan(&ready); err != nil || !ready {
		return false, err
	}
	tx, e := s.BeginTx(ctx, nil)
	if e != nil {
		return false, e
	}
	defer tx.Rollback()
	var id, first, last int64
	var room, source, raw string
	e = tx.QueryRowContext(ctx, "SELECT id,room,source,items,first,last FROM news_inbox WHERE network=? ORDER BY id LIMIT 1", s.Network).Scan(&id, &room, &source, &raw, &first, &last)
	if errors.Is(e, sql.ErrNoRows) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	var items []v1.FeedItem
	if e = json.Unmarshal([]byte(raw), &items); e != nil {
		return false, e
	}
	for _, i := range items {
		h := sha256.Sum256([]byte(NewsText(i.Title, i.Summary)))
		published := i.Published
		if published < 0 || published > last/1000+86400 {
			published = 0
		}
		_, e = tx.ExecContext(ctx, `INSERT INTO news_items(network,room,source,source_id,url,title,summary,published,first,last,digest) VALUES(?,?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(network,room,source,source_id) DO UPDATE SET first=min(first,excluded.first), last=max(last,excluded.last),
 url=CASE WHEN excluded.last>=last THEN excluded.url ELSE url END,
 title=CASE WHEN excluded.last>=last THEN excluded.title ELSE title END,
 summary=CASE WHEN excluded.last>=last THEN excluded.summary ELSE summary END,
 published=CASE WHEN excluded.last>=last AND excluded.published>0 THEN excluded.published ELSE published END,
 digest=CASE WHEN excluded.last>=last THEN excluded.digest ELSE digest END
 WHERE excluded.last>=last OR excluded.first<first`, s.Network, room, source, i.ID, i.URL, i.Title, i.Summary, published, first, last, hex.EncodeToString(h[:]))
		if e != nil {
			return false, e
		}
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM news_items WHERE id IN (SELECT id FROM news_items WHERE network=? AND room=? ORDER BY last DESC,id DESC LIMIT -1 OFFSET 2000)", s.Network, room); e != nil {
		return false, e
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM news_inbox WHERE id=?", id); e != nil {
		return false, e
	}
	return true, tx.Commit()
}

func (s *Store) pruneNews(now time.Time) error {
	edge := now.AddDate(0, 0, -30).UnixMilli()
	for _, stmt := range []string{"DELETE FROM news_inbox WHERE network=? AND last<?", "DELETE FROM news_items WHERE network=? AND last<?", "DELETE FROM news_embed_usage WHERE network=? AND at<?"} {
		if _, e := s.Exec(stmt, s.Network, edge); e != nil {
			return e
		}
	}
	_, e := s.Exec("DELETE FROM news_vectors WHERE network=? AND (space<>? OR NOT EXISTS(SELECT 1 FROM news_items a WHERE a.network=news_vectors.network AND a.digest=news_vectors.digest))", s.Network, v1.NewsSpace)
	return e
}

// Seed retained observations under today's watch permissions, destination and cutoff.
func (s *Store) SeedNews(ctx context.Context) error {
	watches, e := s.FeedWatches(ctx, "", 0)
	if e != nil {
		return e
	}
	policy, e := s.ToolPolicy()
	if e != nil {
		return e
	}
	for _, w := range watches {
		if w.Paused {
			continue
		}
		role, e := s.ChannelRole(w.Owner, w.Room)
		if e != nil {
			return e
		}
		if !policy.Allows(role, toolspec.FeedWatches.Name, "create") {
			continue
		}
		var data string
		var checked int64
		if e = s.QueryRowContext(ctx, "SELECT snapshot,checked FROM feed_sources WHERE network=? AND source=?", s.Network, w.Source).Scan(&data, &checked); e != nil {
			return e
		}
		if checked < time.Now().AddDate(0, 0, -30).UnixMilli() {
			continue
		}
		var snap v1.FeedSnapshot
		if e = json.Unmarshal([]byte(data), &snap); e != nil {
			return e
		}
		if e = s.QueueNews(ctx, w.Room, w.Source, w.Cutoff, snap.Items, time.UnixMilli(checked)); e != nil {
			return e
		}
	}
	return nil
}
