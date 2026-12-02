package v1

import (
	"cmp"
	"encoding/json"
	"slices"
	"time"
)

// ChannelHistoryBytes bounds the opening dialogue, including line metadata.
const ChannelHistoryBytes = 12 << 10

// MergeLines combines eligible lines from one request, preserving message identity and speaking order.
func MergeLines(existing []Line, groups ...[]Line) []Line {
	lines := slices.Clone(existing)
	indexes := make(map[string]int, len(lines))
	for i, line := range lines {
		indexes[line.MessageID] = i
	}
	for _, group := range groups {
		for _, line := range group {
			if line.MessageID == "" {
				continue
			}
			if i, ok := indexes[line.MessageID]; ok {
				if len(line.Text) > len(lines[i].Text) {
					lines[i] = line
				}
				continue
			}
			indexes[line.MessageID] = len(lines)
			lines = append(lines, line)
		}
	}
	slices.SortStableFunc(lines, func(a, b Line) int {
		ta, _ := time.Parse(time.RFC3339Nano, a.Time)
		tb, _ := time.Parse(time.RFC3339Nano, b.Time)
		return cmp.Compare(ta.UnixMilli(), tb.UnixMilli())
	})
	return lines
}

// HistoryLines decodes the gateway's archive payload. Only call this for history_search.
func HistoryLines(r ToolResult) []Line {
	if r.Status != "ok" {
		return nil
	}
	var page struct {
		Matches   []Line `json:"excerpts"`
		Neighbors []Line `json:"surrounding_context"`
	}
	b, err := json.Marshal(r.Data)
	if err != nil || json.Unmarshal(b, &page) != nil {
		return nil
	}
	return MergeLines(nil, page.Matches, page.Neighbors)
}
