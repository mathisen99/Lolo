package channelreply

import (
	"fmt"
	"strings"
	"testing"

	v1 "lolo.local/contracts/v1"
)

func TestRecentDialogueFollowsVerifiedExchange(t *testing.T) {
	q := v1.Request{Ask: v1.Line{Speaker: "Mira", Person: "verified", MessageID: "now", ReplyTo: "parent", Time: "2026-11-29T18:00:00Z"}, History: []v1.Line{
		{Speaker: "Kai", Person: "other", MessageID: "parent", Text: "direct reply parent"},
		{Speaker: "Mira", Person: "verified", MessageID: "ask", Text: "my question"},
		{Speaker: "Lolo", Person: "bot", MessageID: "answer", ReplyTo: "ask", AddressedTo: "Mira", Text: "my answer"},
		{Speaker: "Mira", Person: "impostor", MessageID: "other", Text: "another identity"},
		{Speaker: "Lolo", Person: "bot", ReplyTo: "other", AddressedTo: "Mira", Text: "their answer"},
		{Speaker: "Lolo", Person: "bot", ReplyTo: "ask", AddressedTo: "Kai", Text: "redirected answer"},
		{Speaker: "Lolo", Person: "bot", ReplyTo: "ask", AddressedTo: "Mira", Text: "answer sent after the new question", Time: "2026-11-29T18:00:01Z"},
	}}
	for i := range 12 {
		q.History = append(q.History, v1.Line{Speaker: "Kai", Person: "other", Text: fmt.Sprint(i)})
	}
	q.History = append(q.History, v1.Line{Speaker: "Mira", Person: "verified", MessageID: "now", Text: "current question"})
	private := RecentDialogue(q, false)
	if len(private) != 2 || private[0].Source != "asker" || private[1].Source != "bot_reply_to_asker" || private[1].Text != "my answer" {
		t.Fatal(private)
	}
	public := RecentDialogue(q, true)
	if len(public) != 6 || public[0].Text != "direct reply parent" || public[1].Text != "my question" || public[2].Text != "my answer" || public[5].Text != "11" {
		t.Fatal(public)
	}
	q.History = []v1.Line{{Text: strings.Repeat("Ö", 300), Person: "verified"}}
	if len([]rune(RecentDialogue(q, true)[0].Text)) != 241 || len([]rune(RecentDialogue(q, false)[0].Text)) != 300 {
		t.Fatal("routing excerpt affected authorization context")
	}
}
