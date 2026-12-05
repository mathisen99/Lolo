// Package responsetext selects public final messages from Responses output.
package responsetext

import (
	"strings"

	"github.com/openai/openai-go/v3/responses"
)

// Final keeps intermediate commentary out of public replies and structured JSON.
// Older responses omit phase; their last assistant message is the final result.
func Final(r *responses.Response) string {
	m := finalMessage(r)
	if m == nil {
		return ""
	}
	var out strings.Builder
	for _, c := range m.Content {
		if c.Type != "output_text" {
			return ""
		}
		out.WriteString(c.Text)
	}
	return out.String()
}

func finalMessage(r *responses.Response) *responses.ResponseOutputItemUnion {
	for i := len(r.Output) - 1; i >= 0; i-- {
		m := &r.Output[i]
		if m.Type != "message" || (m.Role != "" && m.Role != "assistant") || m.Phase == "commentary" {
			continue
		}
		if (m.Phase != "" && m.Phase != "final_answer") || (m.Status != "" && m.Status != "completed") {
			return nil
		}
		return m
	}
	return nil
}
