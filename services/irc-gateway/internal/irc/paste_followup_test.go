package irc

import (
	"strings"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	v1 "lolo.local/contracts/v1"
)

func TestFollowupPasteFormattingAndScope(t *testing.T) {
	const viewer = "https://botbin.net/paste/aBcD1234eFgH"
	const bare = "botbin.net/paste/aBcD1234eFgH"
	const blocked = "[Lolo could not confirm this Botbin URL]"
	for _, tc := range []struct{ display, want string }{
		{viewer, viewer},
		{bare, viewer},
		{viewer + "; see above", viewer + "; see above"},
		{"**" + viewer + "**", "**" + viewer + "**"},
		{"“" + viewer + "”", "“" + viewer + "”"},
		{"[blocks.py](" + bare + ")", "blocks.py (" + viewer + ")"},
		{viewer + "/", viewer},
		{bare + " and " + viewer + ".", viewer + " and ."},
		{strings.ToLower(viewer), blocked},
		{viewer + "0", blocked},
		{viewer + "/extra", blocked},
		{viewer + "?token=other", blocked},
		{viewer + "#other", blocked},
		{"https://files.botbin.net/aBcD1234eFgH.txt", blocked},
		{"https://botbin.net/site/aBcD1234eFgH", blocked},
	} {
		if got := verifiedLinks(tc.display, "", viewer); got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.display, got, tc.want)
		}
	}
	if got := verifiedLinks(bare, ""); got != blocked {
		t.Fatal("invented viewer", got)
	}
}

func TestFollowupPasteDelivery(t *testing.T) {
	const viewer = "https://botbin.net/paste/aBcD1234eFgH"
	const answer = "I checked [blocks.py](botbin.net/paste/aBcD1234eFgH)."
	s := newSession(fixture(t), &wire{outgoing: make(chan string, 16), aiOut: make(chan aiPacket, 4)}, "followup")
	s.ready = true
	s.ai = newAI(t.Context())
	for _, ch := range []string{"#here", "#else"} {
		for _, n := range []string{"Lolo", "Mira"} {
			if err := s.handle(girc.ParseEvent(":" + n + "!u@host JOIN " + ch)); err != nil {
				t.Fatal(err)
			}
		}
	}
	line := v1.Line{MessageID: "prior", Person: "bot", Speaker: "Lolo", Text: "Save " + viewer + "; name it blocks.py."}
	s.remember("#here", "lolo", "", time.Now().Add(-time.Hour), line)
	for _, origin := range []string{"recent", "recalled", "answer_sources", "other room", "summary"} {
		t.Run(origin, func(t *testing.T) {
			ch := "#here"
			if origin == "other room" {
				ch = "#else"
			}
			q := &question{key: ch, room: s.info[ch], mask: "mira!u@host", nick: "Mira", started: time.Now(), ctx: t.Context(), request: v1.Request{ID: "ask", Channel: ch, Ask: v1.Line{Speaker: "Mira", Text: "What does that source do?"}}}
			s.ai.active["ask"] = q
			defer delete(s.ai.active, "ask")
			r := v1.Reply{ID: "ask", Answer: answer}
			switch origin {
			case "recent":
				q.request.History = []v1.Line{line}
			case "recalled":
				q.recalled = []v1.Line{line}
			case "answer_sources", "other room":
				result := s.answerSources(toolJob{lookup: lookup{ctx: t.Context()}, q: q}, "prior")
				if (result.Status == "ok") != (ch == "#here") {
					t.Fatal(result)
				}
			case "summary":
				q.request.History = []v1.Line{line}
				r.Answer = strings.Repeat("long answer ", 150)
				r.Summary = answer
			}
			s.completeAI(completion{id: "ask", reply: r})
			got := strings.Join(q.lines, " ")
			if ch == "#else" {
				if strings.Contains(got, "botbin.net") || !strings.Contains(got, "could not confirm") {
					t.Fatal("wrong room", got)
				}
			} else if strings.Count(got, viewer) != 1 || strings.Contains(got, "could not confirm") || len(q.artifactURLs) != 0 || q.pasteURL != "" {
				t.Fatal("wrong follow-up or new receipt", got)
			}
		})
	}
}
