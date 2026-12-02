package dashboard

import (
	"database/sql"
	"encoding/json"
	"errors"
	"lolo.local/irc-gateway/internal/state"
	"net/http"
	"net/url"
	"os"
)

type networkEvent struct {
	state.Event
	Network string `json:"network"`
}
type feedSource struct {
	name   string
	viewer *Viewer
}

func (v *Viewer) feedRoutes(mux *http.ServeMux) {
	sources := []feedSource{{"Libera", v}}
	if v.Rizon != nil {
		sources = append(sources, feedSource{"Rizon", v.Rizon})
	}
	var names []string
	for _, src := range sources {
		names = append(names, src.name)
		prefix := "GET /api/networks/" + src.name + "/"
		mux.HandleFunc(prefix+"status", src.viewer.status)
		mux.HandleFunc(prefix+"stream", src.viewer.stream)
	}
	mux.HandleFunc("GET /api/networks", func(w http.ResponseWriter, r *http.Request) { jsonReply(w, names) })
	for _, kind := range []string{"requests", "events", "games"} {
		mux.HandleFunc("GET /api/feed/"+kind, func(w http.ResponseWriter, r *http.Request) { mergedHistory(w, r, sources, kind) })
	}
}

func eventHistory(db *sql.DB, p url.Values, before int64) (historyPage, error) {
	var page historyPage
	high, err := highwater(db)
	if err != nil {
		return page, err
	}
	page.Cursor = high
	page.Events, err = events(db, p, 0, before, high, false)
	if len(page.Events) == 200 {
		page.Before = page.Events[len(page.Events)-1].ID
	}
	return page, err
}

type feedBatch struct {
	name string
	// Each unit is either one event or one whole request, in local pagination order.
	units [][]state.Event
	more  bool
}

func mergedHistory(w http.ResponseWriter, r *http.Request, sources []feedSource, kind string) {
	query := r.URL.Query()
	before := map[string]int64{}
	if raw := query.Get("before"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &before); err != nil || before == nil || len(before) != len(sources) {
			http.Error(w, "invalid feed cursor", 400)
			return
		}
		for _, s := range sources {
			if n, ok := before[s.name]; !ok || n < -1 {
				http.Error(w, "invalid feed cursor", 400)
				return
			}
		}
	}
	cursor := map[string]int64{}
	result := []networkEvent{}
	var batches []feedBatch
	var unavailable []string
	for _, src := range sources {
		cursor[src.name] = 0
		if before[src.name] == -1 || (query.Has("network") && query.Get("network") != src.name) {
			before[src.name] = -1
			continue
		}
		// Materialize both keys even when one database cannot be read yet.
		position := before[src.name]
		before[src.name] = position
		db, err := src.viewer.reader()
		if errors.Is(err, os.ErrNotExist) {
			before[src.name] = -1
			continue
		}
		var page historyPage
		if err == nil {
			switch kind {
			case "requests":
				page, err = requestHistory(db, query, position)
			case "games":
				page, err = groupedHistory(db, query, position, "games")
			default:
				page, err = eventHistory(db, query, position)
			}
		}
		if err != nil {
			unavailable = append(unavailable, src.name)
			continue
		}
		cursor[src.name] = page.Cursor
		batch := feedBatch{name: src.name, more: page.Before > 0}
		for i := 0; i < len(page.Events); {
			n := i + 1
			if kind != "events" {
				for n < len(page.Events) && page.Events[n].RequestID == page.Events[i].RequestID {
					n++
				}
			}
			batch.units = append(batch.units, page.Events[i:n])
			i = n
		}
		batches = append(batches, batch)
	}
	limit := 200
	if kind != "events" {
		limit = requestPageSize
	}
	for range limit {
		best := -1
		for i, b := range batches {
			if len(b.units) > 0 && (best < 0 || b.units[0][0].Time > batches[best].units[0][0].Time) {
				best = i
			}
		}
		if best < 0 {
			break
		}
		b := &batches[best]
		unit := b.units[0]
		b.units = b.units[1:]
		before[b.name] = unit[0].ID
		for _, e := range unit {
			result = append(result, networkEvent{e, b.name})
		}
	}
	more := false
	for _, b := range batches {
		if len(b.units) == 0 && !b.more {
			before[b.name] = -1
		} else {
			more = true
		}
	}
	var next string
	if more || len(unavailable) > 0 {
		encoded, _ := json.Marshal(before)
		next = string(encoded)
	}
	// Sources have independent event sequences. Live reconnects resume only their source.
	jsonReply(w, map[string]any{"events": result, "cursor": cursor, "before": next, "unavailable": unavailable})
}
