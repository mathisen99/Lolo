package irc

import (
	"context"
	"fmt"
	v1 "lolo.local/contracts/v1"
	"strings"
	"testing"
	"time"
)

func TestRecoveredHistoryRespectsRoomAndRecipient(t *testing.T) {
	s := newSession(fixture(t), &wire{}, "test")
	s.ai = newAI(context.Background())
	now := time.Now()
	p := s.g.DB.MemoryPerson("#fixture", "m!u@host")
	lines := []v1.Line{{Speaker: "M", Person: p, Text: "compare the two costs", MessageID: "a"}, {Speaker: "Lolo", Person: "bot", Text: "the calculation was incomplete", ReplyTo: "a", AddressedTo: "M", MessageID: "b"}}
	for i, l := range lines {
		if err := s.g.DB.Remember("#fixture", l.Speaker, "", now.Add(time.Duration(i-10)*time.Second), l); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.g.DB.Remember("#other", "private", "", now.Add(-time.Second), v1.Line{MessageID: "other", Speaker: "O", Text: "another room"}); err != nil {
		t.Fatal(err)
	}
	h := s.recentHistory("#fixture", "q", now, now)
	q := v1.Request{Ask: v1.Line{Speaker: "M", Person: p, Text: "Lolo huh?"}}
	q.History = h.Select(now, now, q.Ask.MessageID, 4096)
	got := q.History
	if len(got) != 2 || got[0].Text != lines[0].Text || got[1].AddressedTo != "M" {
		t.Fatal(got)
	}
}

func TestReconnectedRoomRetainsMoreThanOneSearchPage(t *testing.T) {
	s := newSession(fixture(t), &wire{}, "test")
	s.ai = newAI(t.Context())
	now := time.Now()
	for i := 0; i < 15; i++ {
		msg := fmt.Sprint(i)
		if err := s.g.DB.Remember("#room", "j", "", now.Add(time.Duration(i-30)*time.Second), v1.Line{MessageID: msg, Speaker: "J", Text: "turn " + msg}); err != nil {
			t.Fatal(err)
		}
	}
	h := s.recentHistory("#room", "ask", now, now)
	lines := h.Select(now, now, "ask", 4096)
	if len(lines) != 15 || lines[0].Text != "turn 0" {
		t.Fatal(lines)
	}
}

func TestExactArchiveMessageIsScopedAndComplete(t *testing.T) {
	s := newSession(fixture(t), &wire{}, "test")
	now := time.Now()
	q := &question{ctx: t.Context(), key: "#room", started: now, request: v1.Request{ChannelContext: true, Ask: v1.Line{MessageID: "ask"}}}
	j := toolJob{lookup: lookup{ctx: t.Context()}, q: q}
	body := strings.Repeat("x", 700) + " https://media.example.org/image.png"
	for _, v := range []struct {
		id, room string
		ts       time.Time
	}{{"original", "#room", now.Add(-time.Hour)}, {"elsewhere", "#other", now.Add(-time.Hour)}, {"expired", "#room", now.AddDate(0, 0, -91)}, {"later", "#room", now.Add(time.Hour)}} {
		if err := s.g.DB.Remember(v.room, "j", "", v.ts, v1.Line{Speaker: "Julia", Person: "j", MessageID: v.id, Text: body}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"original", "elsewhere", "expired", "later"} {
		read, r := s.prepareHistory(j, map[string]string{"scope": "channel", "view": "message", "keywords": id})
		if r.Status != "" {
			t.Fatal(r)
		}
		page, err := s.g.DB.Recall(t.Context(), read.query)
		if err != nil {
			t.Fatal(err)
		}
		r = s.historyPage(read, page)
		lines := v1.HistoryLines(r)
		if id == "original" {
			if len(lines) != 1 || lines[0].Text != body || lines[0].Speaker != "Julia" {
				t.Fatal(r)
			}
		} else if len(lines) != 0 {
			t.Fatal("crossed archive boundary", id)
		}
	}
	if len(q.recalled) != 1 {
		t.Fatal(q.recalled)
	}
}
