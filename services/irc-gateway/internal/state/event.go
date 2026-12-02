package state

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"lolo.local/contracts/toolspec"
	"strconv"
	"sync/atomic"
	"time"
)

const requestEventIndex = `CREATE INDEX IF NOT EXISTS events_request_id ON events(request_id,id) WHERE request_id<>'';`

type Event struct {
	journalBarrier chan error
	Tool           string `json:"-"`
	Actor          string `json:"actor,omitempty"`
	RequestID      string `json:"request_id,omitempty"`
	ID             int64  `json:"id"`
	Time           int64  `json:"time"`
	Level          string `json:"level"`
	Component      string `json:"component"`
	Name           string `json:"name"`
	Summary        string `json:"summary"`
	Run            string `json:"run"`
	Connection     string `json:"connection,omitempty"`
	Direction      string `json:"direction,omitempty"`
	Numeric        string `json:"numeric,omitempty"`
	Channel        string `json:"channel,omitempty"`
	Detail         string `json:"detail,omitempty"`
	DurationMS     int64  `json:"duration_ms,omitempty"`
	Outcome        string `json:"outcome,omitempty"`
	Body           string `json:"body,omitempty"`
}
type executor interface {
	Exec(string, ...any) (sql.Result, error)
}

func insert(db executor, e Event) error {
	if _, ok := toolspec.Find(e.Tool); !ok {
		e.Tool = ""
	}
	_, err := db.Exec("INSERT INTO events(ts,level,component,name,summary,run,connection,direction,numeric,channel,detail,duration_ms,outcome,actor,request_id,body,public_tool) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,NULLIF(?,''),?)", e.Time, e.Level, e.Component, e.Name, e.Summary, e.Run, e.Connection, e.Direction, e.Numeric, e.Channel, e.Detail, e.DurationMS, e.Outcome, e.Actor, e.RequestID, e.Body, e.Tool)
	return err
}

type Journal struct {
	store    *Store
	queue    chan Event
	done     chan struct{}
	lost     atomic.Uint64
	terminal *slog.Logger
}

func StartJournal(s *Store, output io.Writer) *Journal {
	options := &slog.HandlerOptions{
		Level: slog.LevelDebug,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) == 0 && a.Key == slog.TimeKey {
				return slog.Time(slog.TimeKey, a.Value.Time().UTC())
			}
			return a
		},
	}
	j := &Journal{
		store: s, queue: make(chan Event, 2048), done: make(chan struct{}),
		terminal: slog.New(slog.NewJSONHandler(output, options)),
	}
	go j.write()
	return j
}
func (j *Journal) Emit(e Event) {
	e.Time = time.Now().UTC().UnixMilli()
	e.Run = j.store.Run
	select {
	case j.queue <- e:
	default:
		j.lost.Add(1)
	}
}

// Flush makes already-queued events visible to readers of the journal.
func (j *Journal) Flush(ctx context.Context) error {
	done := make(chan error, 1)
	select {
	case j.queue <- Event{journalBarrier: done}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (j *Journal) Close() { close(j.queue); <-j.done }
func (j *Journal) write() {
	defer close(j.done)
	for first := range j.queue {
		batch := []Event{first}
	drain:
		for len(batch) < 128 {
			select {
			case e, ok := <-j.queue:
				if !ok {
					break drain
				}
				batch = append(batch, e)
			default:
				break drain
			}
		}
		if n := j.lost.Swap(0); n > 0 {
			batch = append(batch, Event{Time: time.Now().UnixMilli(), Run: j.store.Run, Level: "WARN", Component: "logging", Name: "events.omitted", Summary: "Diagnostic queue filled", Detail: strconv.FormatUint(n, 10)})
		}

		var barriers []chan error
		events := batch[:0]
		for _, e := range batch {
			if e.journalBarrier != nil {
				barriers = append(barriers, e.journalBarrier)
				continue
			}
			events = append(events, e)
			var lvl slog.Level
			_ = lvl.UnmarshalText([]byte(e.Level))
			j.terminal.Log(context.Background(), lvl, e.Summary, "component", e.Component, "event", e.Name, "run", e.Run, "connection", e.Connection, "channel", e.Channel, "direction", e.Direction, "numeric", e.Numeric, "detail", e.Detail, "duration_ms", e.DurationMS, "outcome", e.Outcome, "actor", e.Actor, "request_id", e.RequestID)
		}
		err := j.writeBatch(events)
		if err != nil {
			j.terminal.Error("SQLite diagnostic write failed", "error", err, "omitted", len(events))
		}
		for _, done := range barriers {
			done <- err
		}
	}
}

func (j *Journal) writeBatch(events []Event) error {
	if len(events) == 0 {
		return nil
	}
	tx, err := j.store.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, e := range events {
		if err := insert(tx, e); err != nil {
			return err
		}
	}
	return tx.Commit()
}
