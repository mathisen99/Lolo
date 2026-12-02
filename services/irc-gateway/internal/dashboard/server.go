package dashboard

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

//go:embed web/*
var assets embed.FS

type Viewer struct {
	Dir   string
	Rizon *Viewer
	mu    sync.Mutex
	db    *sql.DB
}

func (v *Viewer) reader() (*sql.DB, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.db != nil {
		return v.db, nil
	}
	if _, err := os.Stat(filepath.Join(v.Dir, "lolo.sqlite3")); err != nil {
		return nil, err
	}
	db, err := state.Reader(v.Dir)
	if err != nil {
		return nil, err
	}
	var ver int
	if err = db.QueryRow("PRAGMA user_version").Scan(&ver); err != nil || (ver < 1 || ver > state.SchemaVersion) {
		db.Close()
		return nil, errors.New("gateway database unavailable or incompatible")
	}
	v.db = db
	return db, nil
}
func (v *Viewer) Close() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.db != nil {
		v.db.Close()
		v.db = nil
	}
}
func jsonReply(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(value)
}
func (v *Viewer) status(w http.ResponseWriter, r *http.Request) {
	db, err := v.reader()
	if errors.Is(err, os.ErrNotExist) {
		jsonReply(w, map[string]string{"phase": "awaiting first run"})
		return
	}
	if err != nil {
		http.Error(w, "database unavailable", 503)
		return
	}
	var id, phase string
	var ts int64
	err = db.QueryRow("SELECT id,phase,heartbeat FROM runs ORDER BY started DESC,rowid DESC LIMIT 1").Scan(&id, &phase, &ts)
	if errors.Is(err, sql.ErrNoRows) {
		jsonReply(w, map[string]string{"phase": "awaiting first run"})
		return
	}
	if err != nil {
		http.Error(w, "status unavailable", 503)
		return
	}
	if phase != "stopped" && phase != "failed" && phase != "interrupted" && time.Since(time.UnixMilli(ts)) > 20*time.Second {
		phase = "heartbeat lost"
	}
	status := map[string]any{"run": id, "phase": phase, "heartbeat": ts}
	var observed int64
	var upstream string
	if err := db.QueryRow("SELECT ts,outcome FROM events WHERE run=? AND name='irc.upstream' AND connection=(SELECT connection FROM events WHERE run=? AND name='irc.registered' ORDER BY id DESC LIMIT 1) ORDER BY id DESC LIMIT 1", id, id).Scan(&observed, &upstream); err == nil {
		status["upstream_observed_at"] = observed
		if phase != "registered" || time.Since(time.UnixMilli(observed)) > 5*time.Minute {
			upstream = "unknown"
		}
		status["upstream"] = upstream
	}
	var signon string
	if err := db.QueryRow("SELECT outcome FROM events WHERE run=? AND name='irc.upstream_signon' AND connection=(SELECT connection FROM events WHERE run=? AND name='irc.registered' ORDER BY id DESC LIMIT 1) ORDER BY id DESC LIMIT 1", id, id).Scan(&signon); err == nil && status["upstream"] == "connected" {
		status["upstream_signed_on_at"] = signon
	}
	jsonReply(w, status)
}
func cursor(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if n < 0 {
		return 0, errors.New("negative cursor")
	}
	return n, err
}
func events(db *sql.DB, filter url.Values, after, before, upper int64, ascending bool) ([]state.Event, error) {
	now := time.Now()
	cut := now.Add(-24 * time.Hour).UnixMilli()
	// The dashboard can open a Stage 1 database before its gateway upgrades it.
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return nil, err
	}
	attribution := "'',''"
	searchAttribution := "''"
	if version >= 2 {
		attribution = "actor,request_id"
		searchAttribution = "actor||' '||request_id"
	}
	q := `SELECT id,ts,level,component,name,summary,run,connection,direction,numeric,channel,detail,duration_ms,outcome,` + attribution + `,CASE WHEN ts>? THEN coalesce(body,'') ELSE '' END FROM events WHERE ts>? AND id>?`
	args := []any{cut, now.Add(-7 * 24 * time.Hour).UnixMilli(), after}
	if before > 0 {
		q += " AND id<?"
		args = append(args, before)
	}
	{
		q += " AND id<=?"
		args = append(args, upper)
	}
	if id := filter.Get("request"); id != "" {
		if version < 2 {
			return []state.Event{}, nil
		}
		q += " AND request_id=?"
		args = append(args, id)
	}
	clause, params := eventFilter(filter, searchAttribution, cut)
	q += clause
	args = append(args, params...)
	if ascending {
		q += " ORDER BY id ASC"
	} else {
		q += " ORDER BY id DESC"
	}
	q += " LIMIT 200"
	return readEvents(db, q, args...)
}

func eventFilter(filter url.Values, searchAttribution string, cut int64) (string, []any) {
	var clause string
	var args []any
	for _, key := range []string{"level", "component", "numeric", "connection", "channel"} {
		if val := filter.Get(key); val != "" {
			clause += " AND " + key + "=? COLLATE NOCASE"
			args = append(args, val)
		}
	}
	if v := filter.Get("q"); v != "" {
		clause += ` AND instr(lower(summary||' '||detail||' '||name||' '||channel||' '||numeric||' '||` + searchAttribution + `||' '||CASE WHEN ts>? THEN coalesce(body,'') ELSE '' END),lower(?))>0`
		args = append(args, cut, v)
	}
	return clause, args
}
func readEvents(db *sql.DB, q string, args ...any) ([]state.Event, error) {
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []state.Event{}
	for rows.Next() {
		var e state.Event
		err = rows.Scan(&e.ID, &e.Time, &e.Level, &e.Component, &e.Name, &e.Summary, &e.Run, &e.Connection, &e.Direction, &e.Numeric, &e.Channel, &e.Detail, &e.DurationMS, &e.Outcome, &e.Actor, &e.RequestID, &e.Body)
		if err != nil {
			return nil, err
		}
		if e.Component == "games" && e.Name == "game.failed" {
			e.Detail = v1.GameFailureText(e.Outcome)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
func highwater(db *sql.DB) (int64, error) {
	var id int64
	err := db.QueryRow("SELECT coalesce((SELECT seq FROM sqlite_sequence WHERE name='events'),0)").Scan(&id)
	return id, err
}
func (v *Viewer) history(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query()
	before, err := cursor(p.Get("before"))
	if err != nil {
		http.Error(w, "invalid cursor", 400)
		return
	}
	db, err := v.reader()
	if errors.Is(err, os.ErrNotExist) {
		jsonReply(w, map[string]any{"events": []state.Event{}, "cursor": 0})
		return
	}
	if err != nil {
		http.Error(w, "database unavailable", 503)
		return
	}
	high, err := highwater(db)
	if err != nil {
		http.Error(w, "history unavailable", 503)
		return
	}
	rows, err := events(db, p, 0, before, high, false)
	if err != nil {
		http.Error(w, "history unavailable", 503)
		return
	}
	jsonReply(w, map[string]any{"events": rows, "cursor": high})
}
func (v *Viewer) stream(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query()
	initial := r.Header.Get("Last-Event-ID")
	if initial == "" {
		initial = p.Get("after")
	}
	last, err := cursor(initial)
	if err != nil {
		http.Error(w, "invalid cursor", 400)
		return
	}
	f, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unavailable", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprint(w, ": connected\n\n")
	f.Flush()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		db, err := v.reader()
		if err == nil {
			var first int64
			err = db.QueryRow("SELECT coalesce(min(id),0) FROM events WHERE ts>?", time.Now().Add(-7*24*time.Hour).UnixMilli()).Scan(&first)
			if err != nil {
				return
			}
			high, err := highwater(db)
			if err != nil {
				return
			}
			if last > high || (last > 0 && ((first > last+1) || (first == 0 && high > last))) {
				last = high
				if first > 0 {
					last = first - 1
				}
				fmt.Fprintf(w, "event: gap\nid: %d\ndata: {}\n\n", last)
			}
			for high > last {
				rows, err := events(db, p, last, 0, high, true)
				if err != nil {
					return
				}
				for _, e := range rows {
					b, _ := json.Marshal(e)
					if _, err = fmt.Fprintf(w, "id: %d\ndata: %s\n\n", e.ID, b); err != nil {
						return
					}
					last = e.ID
				}
				if len(rows) < 200 {
					if high > last {
						last = high
						fmt.Fprintf(w, "event: cursor\nid: %d\ndata: {}\n\n", last)
					}
					break
				}
				if r.Context().Err() != nil {
					return
				}
				f.Flush()
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return
		}
		if _, err = fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
			return
		}
		f.Flush()
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
	}
}
func (v *Viewer) Handler() http.Handler {
	mux := http.NewServeMux()
	v.feedRoutes(mux)
	mux.HandleFunc("GET /api/status", v.status)
	mux.HandleFunc("GET /api/events", v.history)
	mux.HandleFunc("GET /api/requests", v.requests)
	mux.HandleFunc("GET /api/stream", v.stream)
	sub, _ := fs.Sub(assets, "web")
	mux.Handle("GET /", http.FileServerFS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if host != "localhost" && host != "127.0.0.1" && host != "::1" {
			http.Error(w, "local host required", 403)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
			http.Error(w, "local origin required", 403)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}
func Serve(ctx context.Context, dir string, port int) error {
	rizonDir := os.Getenv("LOLO_RIZON_STATE_DIR")
	if rizonDir == "" {
		rizonDir = dir + "-rizon"
	}
	v := &Viewer{Dir: dir, Rizon: &Viewer{Dir: rizonDir}}
	defer v.Rizon.Close()
	defer v.Close()
	server := http.Server{Addr: fmt.Sprintf("127.0.0.1:%d", port), Handler: v.Handler(), ReadHeaderTimeout: 5 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	l, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			server.Close()
		case <-done:
		}
	}()
	defer close(done)
	err = server.Serve(l)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
