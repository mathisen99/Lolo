package irc

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	v1 "lolo.local/contracts/v1"
)

// Exercise a normal user's short requests after public messages from a saved
// ignored identity. Only the user's own mentions may start or pay for a turn.
func TestLiveAmbientChannelContext(t *testing.T) {
	withLiveAgent(t, func(s *session, ask liveMention) {
		post := func(nick, body string) {
			t.Helper()
			if err := s.handle(girc.ParseEvent(":" + nick + "!u@fixture PRIVMSG #fixture :" + body)); err != nil {
				t.Fatal(err)
			}
			if len(s.ai.active) != 0 || len(s.ai.queue) != 0 {
				t.Fatal("ambient line started a turn", nick)
			}
		}
		post("NewRelay", "Nice, that connection should stay up now.")
		post("RelayThree", "<+Mira> New Global Poll: Hat ein Käse eine Rewe Haltungsform? Choices: 1) Ja, 2) Nein, 3) Wegen der Milchmann! Vote with $poll 1.")
		reply, _ := ask("NewRelay", "#fixture", "Lolo translate")
		for _, word := range []string{"cheese", "yes", "no", "milk"} {
			if !strings.Contains(reply, word) {
				t.Fatalf("missing %q from English translation: %s", word, reply)
			}
		}
		t.Log("translated poll:", reply)

		post("RelayThree", "The greenhouse door sticks in the rain. The spare key is in the blue watering can. Lolo, remind me tomorrow.")
		post("Tester", "My bus is late again.")
		reply, _ = ask("NewRelay", "#fixture", "Lolo where was the key again?")
		if !strings.Contains(reply, "blue watering can") {
			t.Fatal("lost the relevant earlier remark", reply)
		}
		t.Log("recalled location:", reply)
		var requests int
		if err := s.g.DB.QueryRow("SELECT count(*) FROM billing_requests").Scan(&requests); err != nil || requests != 2 {
			t.Fatal("unexpected billed requests", requests, err)
		}
	})
}

// Seed the failed clarification as if a previous gateway had already sent it.
// The new turn recovers this transcript through the usual reconnect path.
func TestLiveAmbientContextAfterClarification(t *testing.T) {
	withLiveAgent(t, func(s *session, ask liveMention) {
		const room = "#fixture"
		now := time.Now()
		asker := s.g.DB.MemoryPerson(room, "newrelay!u@fixture")
		relay := s.g.DB.MemoryPerson(room, "relaythree!u@fixture")
		for i, line := range []v1.Line{
			{Speaker: "RelayThree", Person: relay, MessageID: "announcement", Text: "<Kai> Der letzte Zug nach Berlin fährt um Mitternacht."},
			{Speaker: "NewRelay", Person: asker, MessageID: "question", Text: "Lolo translate"},
			{Speaker: "Lolo", Person: "bot", MessageID: "clarification", ReplyTo: "question", AddressedTo: "NewRelay", Text: "What should I translate, and into which language?"},
		} {
			if err := s.g.DB.Remember(room, s.fold(line.Speaker), "", now.Add(time.Duration(i-3)*time.Second), line); err != nil {
				t.Fatal(err)
			}
		}
		reply, _ := ask("NewRelay", room, "Lolo hmm")
		if !strings.Contains(reply, "berlin") || !strings.Contains(reply, "midnight") {
			t.Fatal("missed the unresolved request after clarification", reply)
		}
		t.Log("recovered exchange:", reply)
	})
}

func TestLiveArchiveHandoff(t *testing.T) {
	withLiveAgent(t, func(s *session, ask liveMention) {
		const nick = "Bea"
		if err := s.handle(girc.ParseEvent(":Bea!u@fixture JOIN #fixture")); err != nil {
			t.Fatal(err)
		}
		person := s.g.DB.MemoryPerson("#fixture", "bea!u@fixture")
		at := time.Now().Add(-48 * time.Hour)
		if err := s.g.DB.Remember("#fixture", "bea", "", at, v1.Line{MessageID: "baking", Person: person, Speaker: nick, Text: "My baking powder ran out. Can I use baking soda in my lemon cake?"}); err != nil {
			t.Fatal(err)
		}
		reply, calls := ask("Tester", "#fixture", "Lolo, could you answer the baking question somebody left here two days ago?")
		if !slices.Contains(calls, "history_search") || !strings.HasPrefix(reply, "privmsg #fixture :bea: ") || !strings.Contains(reply, "acid") && !strings.Contains(reply, "lemon") {
			t.Fatal(calls, reply)
		}
	})
}

func TestLiveSharedNoteAfterIncompleteHistory(t *testing.T) {
	withLiveAgent(t, func(s *session, ask liveMention) {
		const room = "#fixture"
		const author = "tester!u@fixture"
		at := time.Now().Add(-40 * time.Hour)
		line := v1.Line{
			Speaker: "Tester", Person: s.g.DB.MemoryPerson(room, author), MessageID: "meetup-booking", Time: at.UTC().Format(time.RFC3339Nano),
			Text: "The lantern meetup was originally booked for Birch Hall. We've moved it. The final booking and the reason are in the shared channel note called Lantern.",
		}
		if err := s.g.DB.Remember(room, "tester", "", at, line); err != nil {
			t.Fatal(err)
		}
		if _, err := s.g.DB.ChangeNote(t.Context(), room, author, "channel", "save", "Lantern: confirmed at Copper Loft. The lift at the first venue is being replaced.", "booking-confirmation", 0, false); err != nil {
			t.Fatal(err)
		}
		reply, calls := ask("NewRelay", room, "Lolo where did the lantern meetup end up and why did it move?")
		if !strings.Contains(reply, "copper loft") || !(strings.Contains(reply, "lift") || strings.Contains(reply, "elevator")) {
			t.Fatal("missing confirmed venue or reason", reply, calls)
		}
	})
}
