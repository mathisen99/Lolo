package conversation

import (
	"encoding/json"
	v1 "lolo.local/contracts/v1"
	"strings"
	"testing"
	"time"
)

func TestBoundedSpeakerHistory(t *testing.T) {
	now := time.Now()
	h := New()
	p := "channel-specific-speaker"
	for i := 0; i < 120; i++ {
		h.Add(now, v1.Line{Speaker: "Other", Text: strings.Repeat("crowd ", 22)})
	}
	h.Add(now, v1.Line{Speaker: "Nick", Person: p, Text: "Mira has the receipt"})
	chosen := h.Select(now, now, "", v1.HistoryLimit)
	b, _ := json.Marshal(chosen)
	if len(h.lines) != 100 || len(b) > 1024 || !strings.Contains(string(b), "receipt") {
		t.Fatal(len(h.lines), len(b))
	}
	if len(h.Select(now.Add(31*time.Minute), now, "", v1.HistoryLimit)) != 0 {
		t.Fatal("expired history")
	}
}

func TestRecentLinesSurviveBusyChannelAndQueue(t *testing.T) {
	now := time.Now()
	h := New()
	for range 30 {
		h.Add(now.Add(-time.Minute), v1.Line{Speaker: "Asker", Person: "a", Text: strings.Repeat("older exchange ", 10)})
	}
	h.Add(now.Add(-time.Second), v1.Line{Speaker: "Peer", Person: "p", Text: "new detail"})
	h.Add(now, v1.Line{MessageID: "ask", Speaker: "Asker", Person: "a", Text: "Lolo?"})
	h.Add(now.Add(time.Second), v1.Line{Speaker: "Peer", Person: "p", Text: "after the question"})
	h.Add(now.Add(2*time.Second), v1.Line{Speaker: "Lolo", Person: "bot", Text: "prior turn finished"})
	lines := h.Select(now.Add(time.Minute), now, "ask", 300)
	if len(lines) != 2 || lines[0].Text != "new detail" || lines[1].Text != "prior turn finished" {
		t.Fatal(lines)
	}
	// A busy room can evict the question while it is waiting in the queue.
	for range 100 {
		h.Add(now.Add(time.Minute), v1.Line{Speaker: "Peer", Text: "later message"})
	}
	if got := h.Select(now.Add(time.Minute), now, "ask", 300); len(got) != 0 {
		t.Fatal("later chatter leaked into queued question", got)
	}
}
