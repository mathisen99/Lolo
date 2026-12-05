package toolspec

var ChannelRules = Definition{
	Name: "channel_rules", Gateway: true, Minimum: Normal, Mutation: true, ReadOnlyActions: []string{"list"},
	Description: "Manage standing rules for Lolo's replies in the current channel. They apply to requests from ordinary members and admins. Requests from the verified bot owner are exempt. Rules can specify which topics Lolo should decline. List returns the saved keys and rules. Set adds or replaces a rule by key. Remove deletes that key. Changes require the speaker's request to change behavior for this room.",
	Fields: map[string]string{
		"action": "list, set or remove",
		"key":    "Short stable lowercase ASCII label. Reuse an existing rule's key to replace or remove it. Empty for list.",
		"rule":   "Concise instruction for replies in this channel, in any language. Empty for list or remove.",
	},
	Operations: []Operation{{"list", Normal, "List this channel's reply rules"}, {"set", Admin, "Save a reply rule for this channel"}, {"remove", Admin, "Remove a reply rule from this channel"}},
}
