package openai

import (
	"encoding/json"
	"lolo.local/ai-worker/internal/features/browserbase"
	"lolo.local/ai-worker/internal/features/citations"
	"lolo.local/ai-worker/internal/features/websearch"
	"lolo.local/contracts/toolspec"
)

// Hand the coordinator bounded observations even if the child's final draft fails.
type observation struct {
	Tool       string   `json:"tool"`
	Excerpt    string   `json:"excerpt"`
	Sources    []string `json:"source_urls,omitempty"`
	Candidates []string `json:"candidate_urls,omitempty"`
	Partial    bool     `json:"partial,omitempty"`
}

func excerpt(text string, n int) string {
	r := []rune(text)
	if len(r) <= n {
		return text
	}
	return string(r[:n]) + "…"
}
func (x *agentExecution) observe(c call, r outcome) {
	if len(x.observations) >= 4 || c.name == toolspec.Python.Name {
		return
	}
	sources := citations.URLs(r.result)
	o := observation{Tool: c.name, Sources: sources[:min(3, len(sources))]}
	switch data := r.result.Data.(type) {
	case websearch.Findings:
		o.Excerpt = excerpt(data.Text, 700)
		o.Partial = data.Incomplete
		for _, source := range data.Candidates[:min(3-len(o.Sources), len(data.Candidates))] {
			o.Candidates = append(o.Candidates, source.URL)
		}
	case browserbase.Page:
		o.Excerpt = excerpt(data.Text, 700)
		o.Partial = data.Truncated || data.MayNeedJavaScript
	default:
		b, err := json.Marshal(data)
		if err != nil {
			return
		}
		o.Excerpt = excerpt(string(b), 700)
	}
	x.observations = append(x.observations, o)
}
