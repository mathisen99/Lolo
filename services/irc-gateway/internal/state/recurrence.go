package state

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// The original due date stays in reminders for replay deduplication. Scheduling
// changes live in a separate row, including the wall-clock anchor of a repeat.
const schedulesSchema = `
CREATE TABLE IF NOT EXISTS reminder_schedules(id INTEGER PRIMARY KEY REFERENCES reminders(id) ON DELETE CASCADE, rule TEXT NOT NULL,zone TEXT NOT NULL,anchor INTEGER NOT NULL,next_at INTEGER NOT NULL);
`

func NextOccurrence(rule, zone string, anchor, after time.Time) (time.Time, error) {
	loc, e := time.LoadLocation(zone)
	if e != nil {
		return time.Time{}, e
	}
	if d, e := time.ParseDuration(rule); e == nil && d >= time.Minute && d <= 365*24*time.Hour {
		if after.Before(anchor) {
			return anchor, nil
		}
		return after.Add(d - after.Sub(anchor)%d), nil
	}
	a := anchor.In(loc)
	b := after.In(loc)
	day := 1
	switch rule {
	case "daily":
	case "weekly":
		day = 7
	case "fortnightly":
		day = 14
	case "monthly":
		for months := max(0, (b.Year()-a.Year())*12+int(b.Month()-a.Month())); ; months++ {
			first := time.Date(a.Year(), a.Month()+time.Month(months), 1, a.Hour(), a.Minute(), a.Second(), a.Nanosecond(), loc)
			last := time.Date(first.Year(), first.Month()+1, 0, 12, 0, 0, 0, loc).Day()
			n := first.AddDate(0, 0, min(a.Day(), last)-1)
			if n.After(after) {
				return n, nil
			}
		}
	default:
		return time.Time{}, errors.New("invalid recurrence")
	}
	ordinal := func(t time.Time) int64 {
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Unix() / 86400
	}
	for n := max(0, int(ordinal(b)-ordinal(a))/day); ; n++ {
		next := a.AddDate(0, 0, n*day)
		if next.After(after) {
			return next, nil
		}
	}
}
func (s *Store) Reschedule(ctx context.Context, id int64, room, mask, rule, zone string, due int64) error {
	var got int64
	return s.QueryRowContext(ctx, `INSERT INTO reminder_schedules(id,rule,zone,anchor,next_at) SELECT id,?,?,?,? FROM reminders WHERE network=? AND room=? AND sender_mask=? AND id=? AND finished IS NULL ON CONFLICT(id) DO UPDATE SET rule=excluded.rule,zone=excluded.zone,anchor=excluded.anchor,next_at=excluded.next_at RETURNING id`, rule, zone, due, due, s.Network, room, mask, id).Scan(&got)
}
func (s *Store) ReminderWritten(id int64, mask string, now time.Time) error {
	tx, e := s.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	// Bind the observed recipient and obtain the SQLite writer lock before reading the schedule.
	if _, e = tx.Exec("UPDATE reminders SET target_mask=CASE WHEN target_mask='' THEN ? ELSE target_mask END WHERE network=? AND id=? AND finished IS NULL", mask, s.Network, id); e != nil {
		return e
	}
	var rule, zone string
	var anchor int64
	e = tx.QueryRow(`SELECT s.rule,s.zone,s.anchor FROM reminder_schedules s JOIN reminders r ON r.id=s.id WHERE r.network=? AND r.id=? AND r.finished IS NULL`, s.Network, id).Scan(&rule, &zone, &anchor)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return e
	}
	if rule == "" {
		_, e = tx.Exec("UPDATE reminders SET status='sent',finished=? WHERE id=? AND network=? AND finished IS NULL", now.UnixMilli(), id, s.Network)
	} else {
		next, err := NextOccurrence(rule, zone, time.UnixMilli(anchor), now)
		if err != nil {
			return err
		}
		_, e = tx.Exec("UPDATE reminder_schedules SET next_at=? WHERE id=?", next.UnixMilli(), id)
	}
	if e != nil {
		return e
	}
	return tx.Commit()
}
