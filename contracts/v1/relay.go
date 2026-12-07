// Package v1 defines messages carried over Lolo's private worker socket.
package v1

import (
	"lolo.local/contracts/modelpolicy"
	"lolo.local/contracts/toolspec"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const InputLimit = 2048
const HistoryLimit = 1024
const OutputLimit = 3072

type Line struct {
	MessageID       string `json:"message_id,omitempty"`
	ReplyTo         string `json:"reply_to,omitempty"`
	RecipientPerson string `json:"-"` // Gateway-only identity for the addressee in channel history.
	AddressedTo     string `json:"addressed_to,omitempty"`
	Priority        int    `json:"priority,omitempty"`
	Speaker         string `json:"speaker"`
	Person          string `json:"person"` // Opaque identity, scoped to the channel and verified mask.
	Text            string `json:"text"`
	Time            string `json:"time"`
}
type StepResult struct {
	Tool    string `json:"tool"`
	Outcome string `json:"outcome"`
	Reason  string `json:"reason,omitempty"`
	Count   int    `json:"count"`
}
type Attempt struct {
	Outcome string       `json:"outcome"`
	Steps   []StepResult `json:"tool_results,omitempty"`
}
type Facts struct {
	ApprovedPage       string                `json:"approved_page_brief,omitempty"`
	ReplyTo            string                `json:"reply_to,omitempty"`
	PreviousFailure    *Attempt              `json:"previous_answer_failure,omitempty"`
	ReplyPreferences   map[string]string     `json:"reply_preferences,omitempty"`
	ChannelRules       map[string]string     `json:"channel_rules,omitempty"`
	ChannelRulesExempt bool                  `json:"channel_rules_exempt,omitempty"` // The gateway verified the original asker as the bot owner.
	Evidence           map[string]ToolResult `json:"evidence,omitempty"`

	Network  string   `json:"network,omitempty"`
	Now      string   `json:"now,omitempty"`
	Topic    string   `json:"topic,omitempty"`
	Members  []string `json:"members,omitempty"`
	Total    int      `json:"total,omitempty"`
	Complete bool     `json:"complete,omitempty"`
}
type Request struct {
	NetworkPersonalNotes bool     `json:"network_personal_notes,omitempty"`
	BatchReportClose     bool     `json:"batch_report_close,omitempty"`
	MentionedMembers     []string `json:"mentioned_members,omitempty"` // Verified peers named in the current message; routing context only.

	TradingOrderTerms bool `json:"trading_order_terms,omitempty"`

	HostActions        bool                 `json:"host_actions,omitempty"`
	HostShell          bool                 `json:"host_shell,omitempty"`
	BrowserPages       bool                 `json:"browser_pages,omitempty"`
	ChannelContext     bool                 `json:"channel_context,omitempty"`
	ResolveRecipient   bool                 `json:"-"`
	InspectionOnly     bool                 `json:"-"`
	ResourceURLs       []string             `json:"-"` // Public sources and confirmed outputs available during this request.
	HistoryPaging      bool                 `json:"history_paging,omitempty"`
	Participation      bool                 `json:"participation,omitempty"` // Gateway understands terminal silent turns.
	ModelDefault       *modelpolicy.Profile `json:"model_default,omitempty"`
	ChannelAdminScopes bool                 `json:"channel_admin_scopes,omitempty"`
	OwnerUserTargets   bool                 `json:"owner_user_targets,omitempty"`
	OwnerBudget        bool                 `json:"owner_budget,omitempty"`
	ReplyBytes         int                  `json:"reply_bytes,omitempty"`
	Metered            bool                 `json:"metered,omitempty"`
	Deadline           int64                `json:"deadline_ms,omitempty"`
	ID                 string               `json:"id"`
	Bot                string               `json:"bot"`
	Channel            string               `json:"channel"`
	Ask                Line                 `json:"ask"`
	Facts              Facts                `json:"facts"`
	ToolAccess         *toolspec.Grants     `json:"tool_access,omitempty"`
	Tools              bool                 `json:"tools,omitempty"`
	History            []Line               `json:"history,omitempty"`
}

// ReplyNick is for presentation only. Ask.Speaker is always the authenticated requester.
func (q Request) ReplyNick() string {
	if q.Facts.ReplyTo != "" {
		return q.Facts.ReplyTo
	}
	return q.Ask.Speaker
}

type Usage struct {
	Rounds     int   `json:"model_calls,omitempty"`
	CacheWrite int64 `json:"cache_write,omitempty"`
	Input      int64 `json:"input"`
	Cached     int64 `json:"cached"`
	Output     int64 `json:"output"`
	Reasoning  int64 `json:"reasoning"`
}
type Reply struct {
	Silent     bool     `json:"silent,omitempty"`
	PasteURL   string   `json:"paste_url,omitempty"`
	ID         string   `json:"id"`
	Answer     string   `json:"answer"`
	Summary    string   `json:"summary"`
	SourceURLs []string `json:"source_urls,omitempty"`
	Usage      Usage    `json:"usage"`
	Failure    string   `json:"failure,omitempty"`
}
type Paste struct {
	Metered bool   `json:"metered,omitempty"`
	ID      string `json:"id"`
	Answer  string `json:"answer"`
}
type Link struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

func ViewerURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host == "botbin.net" && u.User == nil && len(u.Path) > 1 && len(s) <= 230 && !strings.ContainsAny(s, " \r\n\t")
}

func Socket() string {
	if p := os.Getenv("LOLO_WORKER_SOCKET"); p != "" {
		return p
	}
	if p := os.Getenv("XDG_RUNTIME_DIR"); p != "" {
		return filepath.Join(p, "lolo-ai", "worker.sock")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "lolo-ai", "worker.sock")
}
