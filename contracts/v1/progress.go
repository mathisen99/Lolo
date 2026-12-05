package v1

import (
	"regexp"
	"strings"
	"time"
)

const ProgressDelay = 45 * time.Second

var progressCode = regexp.MustCompile("\x60[^\x60]*(?:\x60|$)")
var progressHost = regexp.MustCompile(`[\pL\pN-]\.[\pL]`)

// ProgressQuestion retains the public wording of a request while dropping links,
// paths, email addresses and quoted code that could otherwise be repeated on IRC.
func ProgressQuestion(text string) string {
	var words []string
	for _, field := range strings.Fields(progressCode.ReplaceAllString(text, " ")) {
		word := strings.Trim(field, ".,;:!?()[]{}<>\"“”")
		if word != "" && !strings.ContainsAny(word, "/\\@=\x60") && !progressHost.MatchString(word) {
			words = append(words, word)
		}
	}
	return strings.Join(words, " ")
}

// A progress request has no conversation archive, credentials or tool capability.
type ProgressLine struct {
	Speaker string `json:"speaker"`
	To      string `json:"addressed_to,omitempty"`
	Text    string `json:"text"`
}
type ProgressTool struct {
	Name      string `json:"name"`
	Operation string `json:"operation,omitempty"`
	Subject   string `json:"subject,omitempty"` // Public phrase selected for this call from the originating question.
	Site      string `json:"site,omitempty"`    // Public site of the current authorized page read.
}

type ProgressRequest struct {
	Speaker          string            `json:"speaker,omitempty"`
	Context          []ProgressLine    `json:"recent_exchange,omitempty"`
	PreviousFailure  *Attempt          `json:"previous_answer_failure,omitempty"`
	ReplyPreferences map[string]string `json:"reply_preferences,omitempty"`
	ChannelRules     map[string]string `json:"channel_rules,omitempty"`
	Metered          bool              `json:"metered,omitempty"`
	ID               string            `json:"id"`
	Bot              string            `json:"bot"`
	Question         string            `json:"question"`
	Queued           bool              `json:"queued"`
	Answering        bool              `json:"answering,omitempty"` // Main model is working without an active tool.
	WaitSeconds      int               `json:"wait_seconds,omitempty"`
	ActiveTool       *ProgressTool     `json:"active_tool,omitempty"`
	Running          []string          `json:"running,omitempty"` // Older gateways send tool names only.
}
type ProgressReply struct {
	ID      string `json:"id"`
	Text    string `json:"text,omitempty"`
	Usage   Usage  `json:"usage"`
	Failure string `json:"failure,omitempty"`
}
