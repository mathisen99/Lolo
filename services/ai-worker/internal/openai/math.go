package openai

import (
	"encoding/json"
	"github.com/openai/openai-go/v3/responses"
	"lolo.local/ai-worker/internal/responsetext"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	v1 "lolo.local/contracts/v1"
)

var agentSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"answer":          map[string]string{"type": "string", "description": "Self-contained channel answer. Choose one to three messages of appropriate depth, within the supplied byte budget. Lead with the finding and put supporting material in a confirmed paste when useful. Present the evidence the speaker asked for, including the decisive numerical comparison when relevant, with units, period and uncertainty. A related metric needs its own scope. Keep within the IRC limit or use an available publisher."},
		"summary":         map[string]string{"type": "string", "description": "Standalone fallback for IRC, in complete sentences. Preserve material figures and qualifications. If publishing, explain what the link contains."},
		"source_urls":     map[string]any{"type": "array", "items": map[string]string{"type": "string"}, "description": "Exact URLs from successful research results, delegated evidence or answer_sources that support claims you actually used in this answer or its paste. Record them even when links are not requested for display. Exclude discovery leads. Empty when no external source was used."},
		"show_sources":    map[string]string{"type": "boolean", "description": "True when the speaker wants sources displayed, including a follow-up asking where information came from. When a confirmed paste already contains the requested references, you may set false."},
		"math_evidence":   map[string]any{"type": "array", "items": map[string]string{"type": "string"}, "description": "For each result you attribute to Python, copy the exact result phrase from a successful Python output line prefixed RESULT: . Use that phrase in the answer itself. The summary may keep or omit results from the answer. Empty when no result is attributed to Python."},
		"python_verified": map[string]string{"type": "boolean", "description": "True when the answer claims a result was verified with Python. Reasoning, proofs and calculations using other methods can be presented in their own right."},
	},
	"required":             []string{"answer", "summary", "python_verified", "math_evidence", "source_urls", "show_sources"},
	"additionalProperties": false,
}

// A receipt is a result explicitly printed by a successful calculation. A
// successful Python call without result lines supplies no calculation evidence.
type mathEvidence map[string]struct{}

func (m mathEvidence) record(output string) {
	for _, line := range strings.Split(output, "\n") {
		value, ok := strings.CutPrefix(strings.TrimSpace(line), "RESULT: ")
		if value = strings.TrimSpace(value); ok && value != "" && len(value) <= 400 {
			m[value] = struct{}{}
		}
	}
}

func (m mathEvidence) supports(text string, claims []string) bool {
	if len(claims) == 0 {
		return false
	}
	for _, claim := range claims {
		if _, ok := m[claim]; !ok || !containsResult(text, claim) {
			return false
		}
	}
	return true
}

// A shorter value inside a different word or number is a different result.
func containsResult(text, claim string) bool {
	for {
		before, after, found := strings.Cut(text, claim)
		if !found {
			return false
		}
		left, _ := utf8.DecodeLastRuneInString(before)
		right, _ := utf8.DecodeRuneInString(after)
		if !unicode.IsLetter(left) && !unicode.IsDigit(left) && !unicode.IsLetter(right) && !unicode.IsDigit(right) {
			return true
		}
		text = after
	}
}

func (m mathEvidence) results() []string { return slices.Sorted(maps.Keys(m)) }

func (m mathEvidence) mathDraft(r *responses.Response) (needed bool, supported bool) {
	var draft struct {
		PythonVerified bool `json:"python_verified"`
		Answer         string
		Evidence       []string `json:"math_evidence"`
	}
	_ = json.Unmarshal([]byte(responsetext.Final(r)), &draft)
	return draft.PythonVerified || len(draft.Evidence) > 0, m.supports(draft.Answer, draft.Evidence)
}

func unverifiedMath(r v1.Reply) v1.Reply {
	r.Failure = "math_unverified"
	r.Answer, r.Summary = "", ""
	return r
}
