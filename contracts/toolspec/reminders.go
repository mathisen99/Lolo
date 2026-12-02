package toolspec

var Reminders = Definition{
	Name: "manage_reminders", Gateway: true, Mutation: true, ReadOnlyActions: []string{"list"}, Minimum: Normal,
	Description: "Save one-time or recurring reminders for the asker or another IRC nick, including absent users. Delivery is public in this channel, attributed to the asker. Timed reminders wait for the recipient if absent. Join reminders wait for their next arrival. A previously unknown nick is addressed by nickname. Confirm a saved reminder with its ID. List or cancel the asker's reminders here, including repeats addressed to their verified identity. Reschedule a reminder the asker created using the same ID.",
	Fields: map[string]string{
		"action":  "create, list, reschedule or cancel",
		"nick":    "On create, recipient nick or empty for the asker. Otherwise empty.",
		"when":    "On create, join, a positive relative duration such as 10m or 2h30m, or an absolute RFC3339 timestamp with UTC offset. Use the channel's local time for unspecified zones. For repeats append |RULE|IANA_ZONE where RULE is daily, weekly, fortnightly, monthly or a positive duration of at least one minute. Calendar repeats follow local wall time. On reschedule supply the complete new timed schedule. Otherwise empty.",
		"message": "On create, the short public reminder text, up to 240 UTF-8 bytes. Otherwise empty.",
		"id":      "On cancel, the reminder ID. Otherwise empty.",
	},
	Operations: []Operation{{"create", Normal, "Schedule a reminder"}, {"reschedule", Normal, "Change an own reminder schedule"}, {"list", Normal, "List own pending reminders"}, {"cancel", Normal, "Cancel an own pending reminder"}},
}
