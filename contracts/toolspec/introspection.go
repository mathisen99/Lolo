package toolspec

var Source = Definition{
	Name: "inspect_source", Minimum: Normal,
	Description: "Inspect reviewed implementation source shipped with Lolo. Get the running version, official source repository and download page for prebuilt Linux packages, list reviewed paths, search for matching lines with context, or read a file excerpt. Search hits and excerpts include GitHub line links when the build identifies its commit. Use a short inclusive read range to cite the precise passage. Snapshot coverage is partial.",
	Fields: map[string]string{
		"action": "Operation on the public source snapshot.",
		"query":  "For list, optional substring of a file path. For search, a case-insensitive Go regular expression, including a word, symbol or alternatives. Empty for read and repository.",
		"path":   "Exact path from the snapshot for read, optional directory or file for list and search. Paths are relative to the repository root. Empty for repository.",
		"start":  "One-based result position or source line number. For read, an inclusive range such as 12-18 is also accepted. Empty starts at 1. Continue with next_start. Empty for repository.",
	},
	Choices: map[string][]string{"action": {"repository", "list", "search", "read"}}, AllowEmpty: []string{"query", "path", "start"},
}

var TaskActivity = Definition{
	Name: "task_activity", Gateway: true, Minimum: Normal,
	Description: "Find requests in this channel over the last seven days through the time of this lookup. Lists request IDs and times. Inspect identifies owner-targeted personal operations and returns recorded tool starts by name, sanitized outcomes, provider usage and a chronological page of activity. Linked game builds include their announced outcome and playable URL while valid. Public mentions skipped by reply protection include the reason even after the pause expires. Log gaps and unrecognized reasons are possible. Channel scope includes other speakers' public mentions and publicly answered requests. Queued and generating events show when a request waited and started. Two requests can run concurrently on a gateway, including in the same channel. The asker must stay present for delivery.",
	Fields: map[string]string{
		"view":      "List matching requests or inspect one request.",
		"scope":     "Own requests in this room, or visible requests in this room.",
		"reference": "For inspect, an exact request ID, a channel message ID from history, or empty for latest matching. Empty for list.",
		"query":     "Optional literal substring of the original public question for list. Empty for inspect.",
		"offset":    "Zero-based page offset, empty for the first page. Continue with next_offset.",
	},
	Choices: map[string][]string{"view": {"list", "inspect"}, "scope": {"self", "channel"}},
}
