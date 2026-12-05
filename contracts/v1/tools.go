package v1

import (
	"encoding/json"
	"lolo.local/contracts/modelpolicy"
	"os"
	"path/filepath"
)

const MaxTools = 8
const MaxToolRounds = 4
const ResearchOutputLimit = 8192

func ToolLimit(l modelpolicy.Limits) int {
	if l.Tools > 0 {
		return min(modelpolicy.MaxTools, l.Tools)
	}
	return MaxTools + max(0, l.Children-2)*2
}
func RoundLimit(l modelpolicy.Limits) int {
	if l.Rounds > 0 {
		return min(modelpolicy.MaxRounds, l.Rounds)
	}
	return MaxToolRounds + max(0, l.Children-2)
}

const DefaultZone = "Europe/Mariehamn"

// The worker's systemd unit removes its own runtime directory when it stops.
func ToolSocket() string {
	if path := os.Getenv("LOLO_TOOL_SOCKET"); path != "" {
		return path
	}
	if runtime := os.Getenv("XDG_RUNTIME_DIR"); runtime != "" {
		return filepath.Join(runtime, "lolo-gateway", "tools.sock")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "lolo-gateway", "tools.sock")
}

type ToolCall struct {
	ProgressSubject  string          `json:"progress_subject,omitempty"`
	GameImages       [][]byte        `json:"game_images,omitempty"`
	InspectionAction string          `json:"inspection_action,omitempty"`
	BrowserPage      bool            `json:"browser_page,omitempty"`
	Agent            string          `json:"agent,omitempty"`
	OverflowSample   string          `json:"overflow_sample,omitempty"`
	Phase            string          `json:"phase,omitempty"`
	Operation        string          `json:"operation,omitempty"`
	CallID           string          `json:"call_id,omitempty"`
	Detail           string          `json:"detail,omitempty"`
	Status           string          `json:"status,omitempty"`
	RequestID        string          `json:"request_id"`
	Round            int             `json:"round,omitempty"`
	RoundUsage       *Usage          `json:"round_usage,omitempty"`
	Name             string          `json:"name"`
	Arguments        json.RawMessage `json:"arguments"`
}
type ToolResult struct {
	ResourceURLs []string `json:"resource_urls,omitempty"` // Observed inputs, independently of citation and delivery receipts.
	Status       string   `json:"status"`
	Count        int      `json:"count"`
	Data         any      `json:"data,omitempty"`
	SourceURLs   []string `json:"source_urls,omitempty"`
}
