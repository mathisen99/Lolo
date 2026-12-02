package irc

import (
	"context"
	"fmt"
	"time"

	"lolo.local/contracts/toolspec"
)

// At most one reminder is handed to the paced IRC writer per tick. Keep it
// pending across disconnects until the writer reports a successful write.
func (s *session) deliverReminder(ctx context.Context, now time.Time) error {
	if !s.ready || s.upstream.state == "disconnected" || len(s.members) == 0 || s.sendingReminder != 0 {
		return nil
	}
	items, err := s.g.DB.DueReminders(ctx, now)
	if err != nil || len(items) == 0 {
		return err
	}
	policy, err := s.g.DB.ToolPolicy()
	if err != nil {
		return err
	}
	for _, r := range items {
		room := s.info[r.Room]
		if room == nil || !s.allowsChannel(r.Room) {
			continue
		}
		mask, present := s.members[r.Room][r.Recipient]
		if r.WaitJoin {
			// A complete NAMES snapshot can also establish that the old visit ended.
			if !present && room.namesComplete {
				if err := s.g.DB.AwaitReminderPresence(r.ID); err != nil {
					return err
				}
			}
			continue
		}
		if mask == "" || (r.TargetMask != "" && mask != r.TargetMask) {
			continue
		}
		sender, err := s.g.DB.Role(r.SenderMask)
		if err != nil {
			return err
		}
		if !policy.Allows(sender, toolspec.Reminders.Name, "create") {
			continue
		}
		line := fmt.Sprintf("PRIVMSG %s :%s: reminder from %s — %s", r.Room, s.displayName(r.Room, r.Recipient), r.SenderNick, r.Body)
		// Commit from the writer even if the session disconnects immediately after Write.
		written := func() error {
			if err := s.g.DB.ReminderWritten(r.ID, mask, time.Now()); err != nil {
				return err
			}
			s.logChannel(r.Room, "INFO", "reminder.sent", fmt.Sprintf("Wrote reminder %d to IRC", r.ID))
			return nil
		}
		select {
		case s.w.aiOut <- aiPacket{id: "reminder", line: line, ctx: ctx, written: written}:
			s.sendingReminder = r.ID
		default:
		}
		break
	}
	return nil
}
