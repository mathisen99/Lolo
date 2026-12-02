package toolspec

var Preferences = Definition{
	Name: "reply_preferences", Gateway: true, Mutation: true, ReadOnlyActions: []string{"list"}, Minimum: Normal,
	Description: "Manage persistent preferences for how Lolo replies to one verified person across channels. A lasting personal preference authorizes saving it. A one-turn instruction applies only to the current answer. Each rule may govern this target's replies only. It cannot direct behavior toward someone else, grant permissions or authorize actions. Ordinary speakers manage themselves. Moderators can manage another exact identity. List to discover existing keys, set to add or replace a rule, or remove an existing key.",
	Fields: map[string]string{
		"action": "list, set or remove",
		"nick":   "Empty for the current speaker; otherwise the exact target nickname",
		"key":    "Short stable lowercase ASCII label for this preference, e.g. language. Reuse existing keys for changes. Empty for list.",
		"rule":   "One concise preference about replies to the target, in any language. Empty for list and remove.",
	},
	Operations: []Operation{{"self", Normal, "Manage own reply preferences"}, {"others", Admin, "Manage someone else's reply preferences"}},
}
