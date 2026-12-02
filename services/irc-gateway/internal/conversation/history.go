package conversation

import (
	"encoding/json"
	v1 "lolo.local/contracts/v1"
	"slices"
	"time"
)

const RecentLines = 100

const RecentWindow = 30 * time.Minute

type entry struct {
	line v1.Line
	at   time.Time
}
type History struct {
	lines []entry
}

func New() *History { return &History{} }
func (h *History) Prune(now time.Time) {
	n := 0
	for n < len(h.lines) && !h.lines[n].at.After(now.Add(-RecentWindow)) {
		n++
	}
	if n > 0 {
		clear(h.lines[:n])
		h.lines = h.lines[n:]
	}
}
func (h *History) Add(now time.Time, line v1.Line) {
	h.Prune(now)
	if len(h.lines) >= RecentLines {
		h.lines[0] = entry{}
		h.lines = h.lines[1:]
	}
	h.lines = append(h.lines, entry{line, now})
}

// Select fits the most recent channel lines into the prompt in speaking order.
// A queued mention can see replies to earlier turns completed while it waited.
// Other participants' later remarks belong to a different turn.
func (h *History) Select(now, received time.Time, messageID string, budget int) []v1.Line {
	h.Prune(now)
	var lines []v1.Line
	used := 2 // JSON array brackets
	for _, e := range slices.Backward(h.lines) {
		if messageID != "" && e.line.MessageID == messageID || e.at.After(received) && e.line.Person != "bot" {
			continue
		}
		b, _ := json.Marshal(e.line)
		if used+len(b)+1 > budget {
			continue
		}
		used += len(b) + 1
		lines = append(lines, e.line)
	}
	slices.Reverse(lines)
	return lines
}
