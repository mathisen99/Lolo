// Package modelpolicy defines the selectable Responses models and Standard token prices.
package modelpolicy

import "slices"

const (
	Sol          = "gpt-6.2-sol"
	Astra        = "gpt-6.2-astra"
	Astra63      = "gpt-6.3-astra"
	Terra        = "gpt-6.1-terra"
	Luna         = "gpt-6-luna"
	PriceVersion = "2026-12-11"
)

type Profile struct {
	Model  string `json:"model"`
	Effort string `json:"effort"`
}
type Rates struct{ Input, Cached, Output int64 }

var catalog = map[string]Rates{
	Sol:     {2000, 100, 10000},
	Astra:   {8000, 400, 40000},
	Astra63: {8000, 400, 40000}, // https://developers.openai.com/api/docs/models/gpt-6.3-astra
	Terra:   {1000, 50, 5000},
	Luna:    {100, 10, 500},
}

func Price(model string) (Rates, bool) { r, ok := catalog[model]; return r, ok }
func Default() Profile                 { return Profile{Sol, "medium"} }
func Helper() Profile                  { return Profile{Luna, "low"} }
func ContextRouter() Profile           { return Profile{Luna, "medium"} }
func (p Profile) Valid() bool {
	if _, ok := catalog[p.Model]; !ok {
		return false
	}
	if p.Effort == "none" {
		return p.Model == Luna || p.Model == Terra
	}
	return slices.Contains([]string{"low", "medium", "high", "xhigh", "max"}, p.Effort)
}
func (p Profile) Ordinary() bool {
	return p.Valid() && (p.Model == Luna || p.Model != Astra && p.Model != Astra63 && slices.Contains([]string{"none", "low", "medium"}, p.Effort))
}

type Limits struct {
	Tools    int `json:"tools"`
	Rounds   int `json:"rounds"`
	Children int `json:"children"`
	Depth    int `json:"depth"`
	Seconds  int `json:"seconds"`
	Output   int `json:"output"`
}

type Route struct {
	Silent         bool      `json:"-"` // Set only by an explicit no_reply decision.
	ReplyTo        string    `json:"reply_to,omitempty"`
	ReplyMessage   string    `json:"reply_message,omitempty"`
	ReviewPrevious bool      `json:"explain_previous"`
	Main           Profile   `json:"main"`
	Children       []Profile `json:"child_models"`
	Limits         Limits    `json:"limits"`
}
type Plan struct {
	RecipientUnresolved  bool              `json:",omitempty"`
	ReplyTo              string            `json:"reply_to,omitempty"`
	RecipientPreferences map[string]string `json:"recipient_preferences,omitempty"`
	ReviewPrevious       bool
	Main                 Profile
	Limits               Limits
	Notice               string
}
type Launch struct {
	Agent, Parent string
	Profile       Profile
}
