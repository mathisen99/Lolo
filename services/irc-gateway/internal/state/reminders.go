package state

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const reminderSchema = `
CREATE TABLE IF NOT EXISTS reminders(
 id INTEGER PRIMARY KEY AUTOINCREMENT, network TEXT NOT NULL, room TEXT NOT NULL,
 sender_mask TEXT NOT NULL, sender_nick TEXT NOT NULL, recipient TEXT NOT NULL, target_mask TEXT NOT NULL,
 body TEXT NOT NULL, due INTEGER NOT NULL, wait_join INTEGER NOT NULL,
 request TEXT NOT NULL, finished INTEGER, status TEXT NOT NULL DEFAULT 'pending',
 UNIQUE(network,room,sender_mask,request,recipient,due,body)
);
CREATE INDEX IF NOT EXISTS reminders_join ON reminders(network,room,recipient) WHERE finished IS NULL AND wait_join=1;
CREATE INDEX IF NOT EXISTS reminders_pending ON reminders(network,due,id) WHERE finished IS NULL;
`

type Reminder struct {
	ID         int64
	Room       string
	SenderMask string
	SenderNick string
	Recipient  string
	TargetMask string
	Body       string
	Due        int64 // Unix milliseconds, or zero for a join.
	Rule, Zone string
	WaitJoin   bool
}

var ErrReminderLimit = errors.New("pending reminder limit")

// A unique previously observed identity binds an offline nick. With no observations
// the reminder remains addressed to the nick in its original public room.
func (s *Store) ReminderMasks(ctx context.Context, nick string) ([]string, error) {
	rows, err := s.QueryContext(ctx, `SELECT mask FROM users WHERE network=? AND substr(mask,1,instr(mask,'!')-1)=? LIMIT 2`, s.Network, nick)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var masks []string
	for rows.Next() {
		var mask string
		if err := rows.Scan(&mask); err != nil {
			return nil, err
		}
		masks = append(masks, mask)
	}
	return masks, rows.Err()
}

func (s *Store) SaveReminder(ctx context.Context, request string, r Reminder) (int64, string, error) {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return 0, "", err
	}
	defer tx.Rollback()
	var id int64
	var status string
	err = tx.QueryRowContext(ctx, `SELECT id,status FROM reminders WHERE network=? AND room=? AND sender_mask=? AND request=? AND recipient=? AND due=? AND body=?`,
		s.Network, r.Room, r.SenderMask, request, r.Recipient, r.Due, r.Body).Scan(&id, &status)
	if err == nil {
		return id, status, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, "", err
	}
	// Limit pending public messages per sender and per destination.
	var full bool
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE sender_mask=?)>=20 OR count(*) FILTER (WHERE room=? AND recipient=?)>=20 FROM reminders WHERE network=? AND finished IS NULL AND (sender_mask=? OR (room=? AND recipient=?))`,
		r.SenderMask, r.Room, r.Recipient, s.Network, r.SenderMask, r.Room, r.Recipient).Scan(&full); err != nil {
		return 0, "", err
	}
	if full {
		return 0, "", ErrReminderLimit
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO reminders(network,room,sender_mask,sender_nick,recipient,target_mask,body,due,wait_join,request)
 VALUES(?,?,?,?,?,?,?,?,?,?) RETURNING id`, s.Network, r.Room, r.SenderMask, r.SenderNick, r.Recipient, r.TargetMask, r.Body, r.Due, r.WaitJoin, request).Scan(&id)
	if err != nil {
		return 0, "", err
	}
	if r.Rule != "" {
		if _, err = tx.ExecContext(ctx, "INSERT INTO reminder_schedules VALUES(?,?,?,?,?)", id, r.Rule, r.Zone, r.Due, r.Due); err != nil {
			return 0, "", err
		}
	}
	return id, "pending", tx.Commit()
}

func (s *Store) pendingReminders(ctx context.Context, filter string, values ...any) ([]Reminder, error) {
	rows, err := s.QueryContext(ctx, `SELECT r.id,room,sender_mask,sender_nick,recipient,target_mask,body,coalesce(s.next_at,due),CASE WHEN s.next_at>0 THEN 0 ELSE wait_join END,coalesce(s.rule,''),coalesce(s.zone,'') FROM reminders r LEFT JOIN reminder_schedules s ON r.id=s.id WHERE network=? AND finished IS NULL AND `+filter+` ORDER BY r.id`, append([]any{s.Network}, values...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Reminder
	for rows.Next() {
		var r Reminder
		if err := rows.Scan(&r.ID, &r.Room, &r.SenderMask, &r.SenderNick, &r.Recipient, &r.TargetMask, &r.Body, &r.Due, &r.WaitJoin, &r.Rule, &r.Zone); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) DueReminders(ctx context.Context, now time.Time) ([]Reminder, error) {
	return s.pendingReminders(ctx, "coalesce(s.next_at,due)<=?", now.UnixMilli())
}
func (s *Store) OwnReminders(ctx context.Context, room, mask string) ([]Reminder, error) {
	return s.pendingReminders(ctx, "room=? AND (sender_mask=? OR (target_mask=? AND s.rule!=\x27\x27))", room, mask, mask)
}
func (s *Store) AwaitReminderPresence(id int64) error {
	_, err := s.Exec("UPDATE reminders SET wait_join=0 WHERE network=? AND id=? AND finished IS NULL", s.Network, id)
	return err
}
func (s *Store) FinishReminder(id int64) error {
	_, err := s.Exec("UPDATE reminders SET status='sent',finished=? WHERE network=? AND id=? AND finished IS NULL", time.Now().UnixMilli(), s.Network, id)
	return err
}
func (s *Store) CancelReminder(ctx context.Context, id int64, room, mask string) error {
	return s.QueryRowContext(ctx, "UPDATE reminders SET status='cancelled',finished=? WHERE network=? AND id=? AND room=? AND (sender_mask=? OR (target_mask=? AND id IN (SELECT id FROM reminder_schedules WHERE rule!=''))) AND finished IS NULL RETURNING id", time.Now().UnixMilli(), s.Network, id, room, mask, mask).Scan(&id)
}

func (s *Store) ReminderJoined(room, nick, mask string) error {
	_, err := s.Exec("UPDATE reminders SET wait_join=0 WHERE network=? AND room=? AND recipient=? AND (target_mask='' OR target_mask=?) AND wait_join=1 AND finished IS NULL", s.Network, room, nick, mask)
	return err
}
