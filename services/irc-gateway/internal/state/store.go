// Package state owns the gateway's SQLite schema and private state directory.
package state

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	_ "modernc.org/sqlite"
)

const SchemaVersion = 10

type Store struct {
	*sql.DB
	Dir, Network, Run string
	memoryKey         []byte
	archive           *sql.DB
}

func Directory() string {
	if s := os.Getenv("LOLO_STATE_DIR"); s != "" {
		return s
	}
	if s := os.Getenv("XDG_STATE_HOME"); s != "" {
		return filepath.Join(s, "lolo")
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".local", "state", "lolo")
}
func Lock(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("use a private Lolo state directory (0700)")
	}
	f, err := os.OpenFile(filepath.Join(dir, "gateway.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("another gateway or maintenance operation holds the state lock")
	}
	return func() { f.Close() }, nil
}
func open(dir, mode string) (*sql.DB, error) {
	p, err := filepath.Abs(filepath.Join(dir, "lolo.sqlite3"))
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: p}
	v := url.Values{"mode": {mode}, "_pragma": {"busy_timeout(1500)", "foreign_keys(1)"}}
	// The journal uses its own connection. Take SQLite's writer lock before a write transaction reads its snapshot.
	if mode != "ro" {
		v.Set("_txlock", "immediate")
	}
	u.RawQuery = v.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err = db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
func Reader(dir string) (*sql.DB, error) { return open(dir, "ro") }
func Open(dir, network, run, channel string) (*Store, error) {
	file, err := os.OpenFile(filepath.Join(dir, "lolo.sqlite3"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = file.Close(); err != nil {
		return nil, err
	}
	db, err := open(dir, "rwc")
	if err != nil {
		return nil, err
	}
	s := &Store{DB: db, Dir: dir, Network: network, Run: run}
	if _, err = db.Exec("PRAGMA journal_mode=WAL"); err == nil {
		err = s.migrate(channel)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	s.archive, err = Reader(dir)
	if err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return errors.Join(s.archive.Close(), s.DB.Close()) }

func (s *Store) migrate(channel string) error {
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > SchemaVersion {
		return fmt.Errorf("unsupported database version %d", version)
	}
	if version == 0 {
		_, err = tx.Exec(`
CREATE TABLE networks (name TEXT PRIMARY KEY);
CREATE TABLE channels (network TEXT, key TEXT, name TEXT NOT NULL, suspended INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(network,key));
CREATE TABLE users (network TEXT, mask TEXT, role TEXT NOT NULL CHECK(role IN ('ignored','normal','admin','owner')), PRIMARY KEY(network,mask));
CREATE UNIQUE INDEX one_owner ON users(role) WHERE role='owner';
CREATE TABLE claim (id INTEGER PRIMARY KEY CHECK(id=1), consumed INTEGER NOT NULL);
INSERT INTO claim VALUES(1,0);
CREATE TABLE runs (id TEXT PRIMARY KEY, started INTEGER NOT NULL, heartbeat INTEGER NOT NULL, phase TEXT NOT NULL);
CREATE TABLE events (id INTEGER PRIMARY KEY AUTOINCREMENT, ts INTEGER NOT NULL, level TEXT NOT NULL, component TEXT NOT NULL, name TEXT NOT NULL, summary TEXT NOT NULL, run TEXT NOT NULL, connection TEXT NOT NULL, direction TEXT NOT NULL, numeric TEXT NOT NULL, channel TEXT NOT NULL, detail TEXT NOT NULL, duration_ms INTEGER NOT NULL DEFAULT 0,outcome TEXT NOT NULL DEFAULT '', body TEXT);
CREATE INDEX events_time ON events(ts);
PRAGMA user_version=1;`)
		if err != nil {
			return err
		}
	}
	if version < 2 {
		if _, err = tx.Exec(`
ALTER TABLE events ADD COLUMN actor TEXT NOT NULL DEFAULT '';
ALTER TABLE events ADD COLUMN request_id TEXT NOT NULL DEFAULT '';
PRAGMA user_version=2;`); err != nil {
			return err
		}
	}
	if version < 3 {
		if _, err = tx.Exec(memorySchema); err != nil {
			return err
		}
	}
	if version < 4 {
		if _, err = tx.Exec(toolPolicySchema); err != nil {
			return err
		}
	}
	if version < 5 {
		if _, err = tx.Exec(imageSchema); err != nil {
			return err
		}
	}
	if version < 6 {
		if _, err = tx.Exec(billingSchema); err != nil {
			return err
		}
	}
	if version < 7 {
		if _, err = tx.Exec(reportsSchema + preferencesSchema + "PRAGMA user_version=7;"); err != nil {
			return err
		}
	}
	if version < 8 {
		for _, column := range []string{"agent", "requested_model", "effort"} {
			var present bool
			if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('billing_calls') WHERE name=?)", column).Scan(&present); err != nil {
				return err
			}
			if !present {
				if _, err = tx.Exec("ALTER TABLE billing_calls ADD COLUMN " + column + " TEXT NOT NULL DEFAULT ''"); err != nil {
					return err
				}
			}
		}
		if _, err = tx.Exec(agentSchema + "DROP TRIGGER IF EXISTS billing_activity;" + billingTrigger); err != nil {
			return err
		}
	}
	if version < 9 {
		if _, err = tx.Exec(guardSchema); err != nil {
			return err
		}
	}
	if version < 10 {
		var present bool
		if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('memory') WHERE name='recipient_person')").Scan(&present); err != nil {
			return err
		}
		if !present {
			if _, err = tx.Exec("ALTER TABLE memory ADD COLUMN recipient_person TEXT NOT NULL DEFAULT ''"); err != nil {
				return err
			}
		}
		if _, err = tx.Exec("PRAGMA user_version=10"); err != nil {
			return err
		}
	}
	// An additive, defaulted column keeps the previous gateway usable on rollback.
	var hasPublicTool bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('events') WHERE name='public_tool')").Scan(&hasPublicTool); err != nil {
		return err
	}
	if !hasPublicTool {
		if _, err = tx.Exec("ALTER TABLE events ADD COLUMN public_tool TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(exchangeSchema + pageRequestSchema + requestEventIndex + caseMappingSchema + reminderSchema + schedulesSchema + noteSchema + channelAdminsSchema + channelRulesSchema + revisionSchema + answerSourcesSchema + gameJobSchema + taskMessageSchema + feedSchema + newsSchema + tradingSchema + mediaQuotaSchema); err != nil {
		return err
	}
	// Older gateways recorded only successes. Do not invent a time for a failed poll.
	var hasAttempt bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('feed_sources') WHERE name='attempted')").Scan(&hasAttempt); err != nil {
		return err
	}
	if !hasAttempt {
		if _, err = tx.Exec(`ALTER TABLE feed_sources ADD COLUMN attempted INTEGER NOT NULL DEFAULT 0;
			UPDATE feed_sources SET attempted=checked WHERE failures=0`); err != nil {
			return err
		}
	}
	if err = tx.QueryRow("SELECT secret FROM memory_key WHERE id=1").Scan(&s.memoryKey); err != nil {
		return err
	}
	r, err := tx.Exec("INSERT OR IGNORE INTO networks VALUES(?)", s.Network)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 1 {
		if channel == "" {
			return errors.New("set IRC_INITIAL_CHANNEL or IRC_ONLY_CHANNEL before starting a new network")
		}
		if _, err = tx.Exec("INSERT INTO channels VALUES(?,?,?,0)", s.Network, strings.ToLower(channel), channel); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (s *Store) BeginRun() error {
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("UPDATE runs SET phase='interrupted' WHERE phase NOT IN ('stopped','interrupted','failed')"); err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE page_requests SET status='interrupted' WHERE network=? AND status='building'", s.Network); err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE agent_runs SET status='interrupted' WHERE status='running'"); err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	if _, err = tx.Exec("INSERT INTO runs VALUES(?,?,?,?)", s.Run, now, now, "starting"); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) Phase(p string) error {
	_, err := s.Exec("UPDATE runs SET phase=?,heartbeat=? WHERE id=?", p, time.Now().UnixMilli(), s.Run)
	return err
}
func (s *Store) Heartbeat() error {
	_, err := s.Exec("UPDATE runs SET heartbeat=? WHERE id=?", time.Now().UnixMilli(), s.Run)
	return err
}
func (s *Store) Prune(now time.Time) error {
	if err := s.pruneTrading(now); err != nil {
		return err
	}
	if err := s.pruneNews(now); err != nil {
		return err
	}
	if err := s.pruneFeeds(now); err != nil {
		return err
	}
	for _, table := range []string{"artifact_receipts", "page_receipts"} {
		if _, e := s.Exec("DELETE FROM "+table+" WHERE created<?", now.Add(-48*time.Hour).UnixMilli()); e != nil {
			return e
		}
	}
	if _, err := s.Exec("DELETE FROM revision_receipts WHERE build NOT IN (SELECT build FROM page_requests) AND build NOT IN (SELECT build FROM artifact_receipts)"); err != nil {
		return err
	}
	if _, err := s.Exec("DELETE FROM reminders WHERE finished<=?", now.Add(-24*time.Hour).UnixMilli()); err != nil {
		return err
	}
	if _, err := s.Exec("DELETE FROM page_requests WHERE expires<=? AND status<>'building'", now.UnixMilli()); err != nil {
		return err
	}
	for _, statement := range []string{"DELETE FROM guard_intake WHERE at<?", "DELETE FROM guard_pauses WHERE until_ms<?"} {
		if _, err := s.Exec(statement, now.Add(-time.Hour).UnixMilli()); err != nil {
			return err
		}
	}
	if _, err := s.Exec("DELETE FROM guard_exchanges WHERE replied<?", now.Add(-loopWindow).UnixMilli()); err != nil {
		return err
	}
	if _, err := s.Exec("DELETE FROM guard_turns WHERE replied<?", now.AddDate(0, 0, -7).UnixMilli()); err != nil {
		return err
	}
	if _, err := s.Exec("DELETE FROM image_uses WHERE at<=?", now.Add(-12*time.Hour).UnixMilli()); err != nil {
		return err
	}
	if _, err := s.Exec("DELETE FROM song_uses WHERE at<=?", now.Add(-12*time.Hour).UnixMilli()); err != nil {
		return err
	}
	if _, err := s.Exec("DELETE FROM memory WHERE at<?", now.AddDate(0, 0, -90).UnixMilli()); err != nil {
		return err
	}
	if _, err := s.Exec("DELETE FROM events WHERE ts < ?", now.Add(-7*24*time.Hour).UnixMilli()); err != nil {
		return err
	}
	if _, err := s.Exec("DELETE FROM runs WHERE heartbeat < ? AND id<>?", now.Add(-7*24*time.Hour).UnixMilli(), s.Run); err != nil {
		return err
	}
	_, err := s.Exec("UPDATE events SET body=NULL WHERE body IS NOT NULL AND ts < ?", now.Add(-24*time.Hour).UnixMilli())
	return err
}
