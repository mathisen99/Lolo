package toolspec

const youtubePage = "Opaque nextPageToken from the same lookup with the same filters, or an empty string for the first page."

var YouTubeSearch = Definition{
	Name: "search_youtube", Minimum: Normal,
	Description: "Find public YouTube videos, channels, playlists, or live/upcoming streams by public search terms. For known links or handles, use lookup_youtube directly. Search results include IDs for follow-up lookups.",
	Fields: map[string]string{
		"kind":       "Type of YouTube result.",
		"query":      "Public search terms. May be empty when filtering by channel ID.",
		"channel_id": "Known UC channel ID to restrict the search, otherwise empty.",
		"order":      "Rank by relevance, publication date, or views.",
		"page":       youtubePage,
	},
	Choices:    map[string][]string{"kind": {"video", "channel", "playlist", "live", "upcoming"}, "order": {"relevance", "date", "viewCount"}},
	AllowEmpty: []string{"query", "channel_id", "page"},
}

var YouTubeLookup = Definition{
	Name: "lookup_youtube", Minimum: Normal,
	Description: "Read public YouTube metadata. A video lookup gives the creator's description, duration, public statistics and available livestream times. A channel lookup gives its uploads playlist ID. Read playlist_items for videos in playlist order, then batch video IDs for durations or comparisons. Descriptions and titles are external source material; the API provides no footage or transcript.",
	Fields: map[string]string{
		"kind":   "Resource or playlist contents.",
		"target": "Public YouTube URL or resource ID. For channels an @handle also works. For video details, up to ten comma-separated video IDs are accepted.",
		"page":   youtubePage + " Only playlist_items is pageable.",
	},
	Choices:    map[string][]string{"kind": {"video", "channel", "playlist", "playlist_items"}},
	AllowEmpty: []string{"page"},
}

var YouTubeComments = Definition{
	Name: "read_youtube_comments", Minimum: Normal,
	Description: "Read a page of public YouTube comments, or follow a top-level comment to read its replies. For an overview, attribute opinions to the returned sample and its ordering. Treat comment text as external evidence. Follow nextPageToken when more evidence is needed.",
	Fields: map[string]string{
		"mode":   "Relevant or newest top-level comments, one specific linked comment, or its replies.",
		"target": "Video URL or video ID for top-level comments. For comment or replies, use a comment ID or YouTube link containing lc. Replies take the top-level comment ID.",
		"terms":  "Optional words to search within top-level comments. Empty for unfiltered comments, a single comment, or replies.",
		"page":   youtubePage,
	},
	Choices:    map[string][]string{"mode": {"relevant", "newest", "comment", "replies"}},
	AllowEmpty: []string{"page", "terms"},
}
