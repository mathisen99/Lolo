package toolspec

const feedSource = "Public RSS or Atom URL, or hackernews:top for the official ranked top stories. Resolve publisher names to verified feed URLs."

var ReadFeed = Definition{
	Name: "read_feed", Gateway: true, Minimum: Normal,
	Description: "Read a public feed once in its supplied order, returning source name and positioned stories with links, titles and short summaries.",
	Fields:      map[string]string{"source": feedSource, "limit": "Number of positions, 1–50. Empty defaults to 10."},
}
var FeedWatches = Definition{
	Name: "manage_feed_watches", Gateway: true, Mutation: true, Minimum: Admin, ReadOnlyActions: []string{"list", "inspect"},
	Description: "Manage ongoing news and public social-account watches on this network. Social watches match public authored posts locally against saved terms and link to each match. Save a complete definition on create or edit. Inspect first when editing. A watch posts new matching developments to its selected joined channel. A top-N popularity request requires a publisher-ranked source. Check the publisher's description when ordering is unclear. The first snapshot is quiet unless current matches are explicitly requested. List and inspect show source health. Checked is the last successful fetch. LastAttempt includes failed polls, Failures counts consecutive failures, Error describes the latest failure and NextCheck is the scheduled poll. LastAlert is the last alert written for this watch. Times are Unix milliseconds, absent or zero when unknown.",
	Fields: map[string]string{
		"action": "Watch operation.", "id": "Watch ID for inspect, edit, pause, resume or remove. Otherwise empty.",
		"source": feedSource + " For account watches use x:HANDLE or bluesky:FULL.HANDLE. Saved accounts have stable IDs, usable on edit.", "order": "ranked for an actual publisher-ranked list, feed for publisher order and social timelines. Leave empty except on create/edit.",
		"limit":   "Number of recent source positions to watch (1–50). Empty defaults to 50 for accounts, 10 for news. Hacker News alerts require at least 30 points while inside this limit.",
		"channel": "Destination for create/edit; empty defaults to this channel.",
		"topic":   "Requested topic description. Empty watches all items.",
		"terms":   "Comma-separated unambiguous topical terms or aliases. A whole phrase match qualifies. For a social topic, supply specific wording, inflections and synonyms that each warrant an alert. If empty, social watches match the literal topic. For news, leave empty for complex criteria requiring judgment.",
		"hints":   "Comma-separated broader related terms, entities and aliases for news classifier review. Unused for social accounts.",
		"initial": "current only when asked to announce matches already present, otherwise empty.",
	},
	Operations: []Operation{{"create", Admin, "Create a watch"}, {"edit", Admin, "Replace a watch definition"}, {"list", Admin, "List saved watches"}, {"inspect", Admin, "Read watch settings and status"}, {"pause", Admin, "Pause updates"}, {"resume", Admin, "Resume with a fresh baseline"}, {"remove", Admin, "Remove a watch"}},
}

var NewsArchive = Definition{
	Name: "search_feed_archive", Gateway: true, Minimum: Normal,
	Description: "Search recent public feed headlines and publisher summaries observed in this channel, including related coverage across its feeds. The archive can match exact wording and semantic similarity. Dates distinguish publisher time from first observation. Result links are discovery leads; the archive contains feed excerpts.",
	Fields:      map[string]string{"query": "Search terms or a compact description of the public news topic, up to 512 UTF-8 bytes. Omit channel participants or private context.", "source": "Optional exact public feed URL or hackernews:top. Empty searches this channel's feeds.", "days": "Lookback from the question time, 1–30 days. Empty defaults to 7.", "limit": "Result count 1–10. Empty defaults to 5."},
}
