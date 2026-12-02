package v1

import "encoding/json"

const (
	FeedPayloadLimit    = 1 << 20 // Includes long URLs and JSON-escaped publisher text.
	FeedFetchPath       = "/v1/feeds/fetch"
	FreeSocialFetchPath = "/v1/feeds/free-account"
	FeedClassifyPath    = "/v1/feeds/classify"
	HackerNewsTop       = "hackernews:top"
	FeedLimit           = 50
	FeedBatchLimit      = 6
	FeedOutputLimit     = 256
)

type FeedItem struct {
	ID, Title, URL, Summary string
	Position                int
	Score                   int   `json:",omitempty"` // Hacker News points at observation time, when supplied.
	Published               int64 `json:",omitempty"` // Publisher timestamp in Unix seconds, when supplied.
}

type FeedFetch struct {
	Source         string
	Limit          int
	ETag, Modified string
	VerifyRankFor  string     `json:",omitempty"` // Interactive setup request ID only.
	Metered        bool       `json:",omitempty"`
	Known          []FeedItem // Previously fetched ranked entries.
}

type FeedSnapshot struct {
	AccountSource                     string `json:",omitempty"` // Verified stable public account for social watches.
	Name, Description, ETag, Modified string
	Ranked                            bool
	Items                             []FeedItem
	Unchanged                         bool
	RetryAfter                        int64 // Publisher's minimum delay in seconds.
	Failure                           string
}

// Nearby contains headlines of potentially related reports. Indices in the
// answer are one-based; zero denotes a distinct development.
type FeedCandidate struct {
	Title, Summary string
	Nearby         []string
}
type FeedBatch struct {
	Topic      string
	Candidates []FeedCandidate
}
type FeedDecision struct {
	Match bool
	Same  int
}
type FeedVerdict struct {
	Decisions []FeedDecision
	Usage     TokenMeter
}

// Reserve one token per JSON byte plus fixed instructions, schema and message framing.
func (b FeedBatch) InputReserve() int64 {
	data, _ := json.Marshal(b)
	return int64(len(data)) + 1024
}
