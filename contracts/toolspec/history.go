package toolspec

import "maps"

var LegacyHistory = Definition{
	Gateway: true, Minimum: Normal, Name: "history_search",
	Operations:  []Operation{{"self", Normal, "Recall the verified asker's own statements."}, {"channel", Normal, "Search shared channel discussions."}},
	Description: "Search this channel’s last 90 days. 'self' searches the verified asker. Use 'channel' for a shared topic or time range. A named speaker requires keywords.",
	Fields: map[string]string{
		"scope": "self or channel", "keywords": "Words the message must contain (all terms), or empty for any message",
		"speaker": "Exact display nick for a topical channel search, otherwise empty",
		"from":    "First local date (YYYY-MM-DD, today, yesterday or empty)", "through": "Last local date inclusive, same format or empty",
		"zone": "IANA timezone or empty for Europe/Mariehamn",
	},
}

var History = func() Definition {
	d := LegacyHistory
	d.Description += " Search eligible archived messages. Results report the exact total within the searched time window. Excerpts are one page; surrounding context does not contribute to the total."
	d.Fields = maps.Clone(d.Fields)
	d.Fields["view"] = "newest or oldest for messages in time order, sample for a summary drawn across the period, count for the total without excerpts"
	d.Fields["offset"] = "Empty on the first call. To continue, pass next_offset with the same filters and view."
	d.Choices = map[string][]string{"view": {"newest", "oldest", "sample", "count"}}
	return d
}()

var ContextHistory = func() Definition {
	d := History
	d.Description += " Matches and neighbors carry their original messages and can be used as inputs to other tools. For one exact message, use view=message and put its message_id in keywords."
	d.Choices = maps.Clone(d.Choices)
	d.Choices["view"] = append([]string{"message"}, History.Choices["view"]...)
	return d
}()

var AddressReply = Definition{
	Name: "address_reply", Minimum: Normal, Gateway: true,
	Description: "Resolve an unclear reply recipient using the original message whose author the asker wants you to answer. The gateway checks their identity and returns the verified recipient and their presentation preferences.",
	Fields:      map[string]string{"message_id": "Exact ID of the intended recipient's question from this channel's conversation or archive."},
}
