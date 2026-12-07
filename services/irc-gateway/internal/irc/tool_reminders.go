package irc

import (
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/lrstanley/girc"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func reminderWhen(due int64) string {
	if due == 0 {
		return "next join"
	}
	loc, _ := location("")
	return time.UnixMilli(due).In(loc).Format(time.RFC3339)
}

func reminderDue(value string, asked time.Time) (int64, bool) {
	if value == "join" {
		return 0, true
	}
	if d, err := time.ParseDuration(value); err == nil && d >= time.Second {
		return asked.Add(d).UnixMilli(), true
	}
	t, err := time.Parse(time.RFC3339, value)
	return t.UnixMilli(), err == nil && t.After(asked)
}

func reminderSchedule(value string, asked time.Time) (int64, string, string, bool) {
	parts := strings.Split(value, "|")
	due, ok := reminderDue(parts[0], asked)
	if !ok || len(parts) != 1 && len(parts) != 3 {
		return 0, "", "", false
	}
	if len(parts) == 1 {
		return due, "", "", true
	}
	if due == 0 || parts[2] == "" || parts[2] == "Local" {
		return 0, "", "", false
	}
	_, e := state.NextOccurrence(parts[1], parts[2], time.UnixMilli(due), asked)
	return due, parts[1], parts[2], e == nil
}
func (s *session) manageReminders(j toolJob, a map[string]string) v1.ToolResult {
	q, subject := j.q, j.subject()
	bad := v1.ToolResult{Status: "invalid_arguments"}
	switch a["action"] {
	case "reschedule":
		id, e := strconv.ParseInt(a["id"], 10, 64)
		due, rule, zone, ok := reminderSchedule(a["when"], q.started)
		if e != nil || id <= 0 || !ok || due == 0 || a["message"] != "" || a["nick"] != "" {
			return bad
		}
		if id == s.sendingReminder {
			return v1.ToolResult{Status: "reminder_unavailable"}
		}
		if e = s.g.DB.Reschedule(j.ctx, id, q.key, subject.mask, rule, zone, due); errors.Is(e, sql.ErrNoRows) {
			return v1.ToolResult{Status: "reminder_unavailable"}
		} else if e != nil {
			return actionError(e)
		}
		return v1.ToolResult{Status: "ok", Count: 1, Data: map[string]any{"id": id, "when": reminderWhen(due), "repeat": rule, "zone": zone}}
	case "list", "cancel":
		if a["nick"] != "" || a["message"] != "" || a["when"] != "" {
			return bad
		}
		if a["action"] == "list" {
			if a["id"] != "" {
				return bad
			}
			items, err := s.g.DB.OwnReminders(j.ctx, q.key, subject.mask)
			if err != nil {
				return actionError(err)
			}
			var list []map[string]any
			for _, item := range items {
				list = append(list, map[string]any{"id": item.ID, "recipient": item.Recipient, "from": item.SenderNick, "can_reschedule": item.SenderMask == subject.mask, "message": item.Body, "when": reminderWhen(item.Due), "repeat": item.Rule, "zone": item.Zone})
			}
			return v1.ToolResult{Status: "ok", Count: len(list), Data: list}
		}
		id, err := strconv.ParseInt(a["id"], 10, 64)
		if err != nil || id <= 0 {
			return bad
		}
		if id == s.sendingReminder {
			return v1.ToolResult{Status: "reminder_unavailable"}
		}
		err = s.g.DB.CancelReminder(j.ctx, id, q.key, subject.mask)
		if errors.Is(err, sql.ErrNoRows) {
			return v1.ToolResult{Status: "reminder_unavailable"}
		}
		if err != nil {
			return actionError(err)
		}
		return v1.ToolResult{Status: "ok", Count: 1, Data: map[string]any{"id": id, "status": "cancelled"}}
	case "create":
		body := strings.TrimSpace(a["message"])
		due, rule, zone, ok := reminderSchedule(a["when"], q.started)
		if !ok || a["id"] != "" || len(body) == 0 || len(body) > 240 || s.g.Trace.ChatText(body) != body {
			return bad
		}
		nick := a["nick"]
		if nick == "" {
			nick = subject.nick
		}
		if !girc.IsValidNick(nick) || len(nick) > 64 || strings.Contains(nick, "?") || s.fold(nick) == s.fold(s.nick) || s.fold(nick) == s.fold(s.g.Config.Nick) {
			return bad
		}
		key := s.fold(nick)
		here, present := s.members[q.key][key]
		mask, explicit := q.explicitMasks[key]
		if j.target.mask != "" && key == s.fold(subject.nick) {
			mask, explicit = subject.mask, true
		}
		if explicit && mask == "" {
			return v1.ToolResult{Status: "ambiguous_recipient"}
		}
		if !explicit {
			mask = here
			if mask == "" {
				mask, _ = s.resolve(nick)
			}
			if mask == "" {
				masks, err := s.g.DB.ReminderMasks(j.ctx, key)
				if err != nil {
					return actionError(err)
				}
				if len(masks) > 1 {
					return v1.ToolResult{Status: "ambiguous_recipient", Data: "Ask for the exact IRC identity."}
				}
				if len(masks) == 1 {
					mask = masks[0]
				}
			}
		}
		sender := q.nick
		if j.target.mask != "" {
			sender += " for " + subject.nick
		}
		r := state.Reminder{Room: q.key, SenderMask: subject.mask, SenderNick: sender, Recipient: key, TargetMask: mask, Body: body, Due: due, Rule: rule, Zone: zone, WaitJoin: due == 0 && present && (here == "" || mask == here)}
		id, status, err := s.g.DB.SaveReminder(j.ctx, q.request.ID, r)
		if errors.Is(err, state.ErrReminderLimit) {
			return v1.ToolResult{Status: "pending_reminder_limit"}
		}
		if err != nil {
			return actionError(err)
		}
		return v1.ToolResult{Status: "ok", Count: 1, Data: map[string]any{"id": id, "status": status, "recipient": nick, "channel": q.request.Channel, "when": reminderWhen(due), "repeat": rule, "zone": zone, "nickname_only": mask == ""}}
	}
	return bad
}
