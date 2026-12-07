package toolspec

import "maps"

// These tools operate on a personal record. Authentication, billing and reply
// delivery still belong to the speaker who invoked the tool.
func UserTarget(name string) bool {
	switch name {
	case Notes.Name, TradingGame.Name, Reminders.Name, History.Name, TaskActivity.Name, PageStatus.Name, BotStatus.Name, GameTask.Name:
		return true
	}
	return false
}

func WithUserTarget(d Definition) Definition {
	if !UserTarget(d.Name) {
		return d
	}
	fields := make(map[string]string, len(d.Fields)+1)
	maps.Copy(fields, d.Fields)
	d.Fields = fields
	fields["target_nick"] = "Exact IRC nickname whose personal records the verified owner asks to manage. Empty for the asker's own records."
	d.Description += " The verified owner may use target_nick to perform this user's self-service operations. Return the result for the named user."
	switch d.Name {
	case Notes.Name:
		d.Description = "List, find, save, update or forget personal notes and bookmarks belonging to the asker or the user the verified owner specifies. Personal searches span this network. Share only the requested details in the IRC reply. Shared notes belong to the current channel. Naming a user selects only that author’s shared notes. Changes require an explicit request."
		if _, ok := fields["channel"]; ok {
			fields["channel"] = "Optional channel filter for personal list or find. Owner-targeted personal changes can specify a channel. An update or deletion without a channel locates the target's note by ID. Otherwise empty."
		}
	case History.Name, TaskActivity.Name:
		fields["target_nick"] += " Use with self scope."
	case Reminders.Name:
		fields["nick"] = "On create, recipient nick, or empty for the selected user. Otherwise empty. target_nick selects whose reminders to manage."
	case PageStatus.Name:
		fields["target_nick"] += " Use with own requests."
	}
	return d
}
