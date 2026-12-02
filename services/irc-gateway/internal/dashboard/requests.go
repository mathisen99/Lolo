package dashboard

import (
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"os"
	"time"

	"lolo.local/irc-gateway/internal/state"
)

const requestPageSize = 30

// Select matching requests first, then read all their events at the same high-water mark.
// Paging by the first retained event keeps long-running requests in a stable position.
func (v *Viewer) requests(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query()
	before, err := cursor(p.Get("before"))
	if err != nil {
		http.Error(w, "invalid cursor", 400)
		return
	}
	db, err := v.reader()
	if errors.Is(err, os.ErrNotExist) {
		jsonReply(w, historyPage{Events: []state.Event{}})
		return
	}
	if err != nil {
		http.Error(w, "database unavailable", 503)
		return
	}
	page, err := requestHistory(db, p, before)
	if err != nil {
		http.Error(w, "request history unavailable", 503)
		return
	}
	jsonReply(w, page)
}

type historyPage struct {
	Events []state.Event `json:"events"`
	Cursor int64         `json:"cursor"`
	Before int64         `json:"before"`
}

func requestHistory(db *sql.DB, p url.Values, before int64) (historyPage, error) {
	return groupedHistory(db, p, before, "ai")
}

func groupedHistory(db *sql.DB, p url.Values, before int64, component string) (historyPage, error) {
	page := historyPage{Events: []state.Event{}}
	var err error
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return page, err
	}
	if version < 2 {
		return page, nil
	}
	if page.Cursor, err = highwater(db); err != nil {
		return page, err
	}
	now := time.Now()
	cut := now.Add(-24 * time.Hour).UnixMilli()
	floor := now.Add(-7 * 24 * time.Hour).UnixMilli()
	filters, values := eventFilter(p, "actor||' '||request_id", cut)
	query := `WITH selected AS (
 SELECT request_id,min(id) AS first FROM events WHERE component=? AND request_id<>'' AND ts>? AND id<=?`
	args := []any{component, floor, page.Cursor}
	if id := p.Get("request"); id != "" {
		query += " AND request_id=?"
		args = append(args, id)
	}
	query += " GROUP BY request_id HAVING max(CASE WHEN 1=1" + filters + " THEN 1 ELSE 0 END)=1"
	args = append(args, values...)
	if before > 0 {
		query += " AND min(id)<?"
		args = append(args, before)
	}
	query += ` ORDER BY first DESC LIMIT ?)
 SELECT e.id,e.ts,e.level,e.component,e.name,e.summary,e.run,e.connection,e.direction,e.numeric,e.channel,e.detail,e.duration_ms,e.outcome,e.actor,e.request_id,
 CASE WHEN e.ts>? THEN coalesce(e.body,'') ELSE '' END
 FROM selected s JOIN events e ON e.request_id=s.request_id WHERE e.request_id<>'' AND e.ts>? AND e.id<=?`
	args = append(args, requestPageSize, cut, floor, page.Cursor)
	if component == "games" {
		query += " AND e.component='games'"
	}
	query += " ORDER BY s.first DESC,e.id"
	page.Events, err = readEvents(db, query, args...)
	if err != nil {
		return page, err
	}
	var last string
	count := 0
	for _, e := range page.Events {
		if e.RequestID != last {
			last = e.RequestID
			count++
			page.Before = e.ID
		}
	}
	if count < requestPageSize {
		page.Before = 0
	}
	return page, nil
}
