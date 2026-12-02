package v1

// A progress request has no conversation archive, credentials or tool capability.
type ProgressLine struct {
	Speaker string `json:"speaker"`
	To      string `json:"addressed_to,omitempty"`
	Text    string `json:"text"`
}
type ProgressTool struct {
	Name      string `json:"name"`
	Operation string `json:"operation,omitempty"`
}

type ProgressRequest struct {
	Speaker          string            `json:"speaker,omitempty"`
	Context          []ProgressLine    `json:"recent_exchange,omitempty"`
	PreviousFailure  *Attempt          `json:"previous_answer_failure,omitempty"`
	ReplyPreferences map[string]string `json:"reply_preferences,omitempty"`
	Metered          bool              `json:"metered,omitempty"`
	ID               string            `json:"id"`
	Bot              string            `json:"bot"`
	Question         string            `json:"question"`
	Queued           bool              `json:"queued"`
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
