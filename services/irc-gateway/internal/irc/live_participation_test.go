package irc

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	"lolo.local/irc-gateway/internal/state"
)

func TestLiveIndirectChannelQuestion(t *testing.T) {
	type line struct{ nick, body string }
	type turn struct {
		mention, recipient string
		want               [][]string
	}
	for _, tc := range []struct {
		name, asker string
		lines       []line
		turns       []turn
	}{
		{
			name: "windows exchange", asker: "Morgan",
			lines: []line{
				{"Lin", "Hello!"},
				{"Sam", "Morning."},
				{"Lin", "I have a Windows account name and need its directory email address."},
				{"Lin", "Is there a directory lookup for that?"},
				{"Lin", "Can I do it in the Entra portal or with PowerShell?"},
			},
			turns: []turn{{"Lolo ^", "Lin", [][]string{
				{"portal", "admin center", "admin centre", "entra"},
				{"powershell", "get-aduser", "get-mguser"},
				{"get-aduser", "get-mguser", "samaccountname", "user principal name", "sign-in", "upn"},
			}}},
		},
		{
			name: "unrelated interjection", asker: "Robin",
			lines: []line{
				{"Bea", "Can I substitute baking soda for baking powder in my cake?"},
				{"Nils", "Back from lunch."},
			},
			turns: []turn{
				{"Lolo, mind taking the baking question?", "Bea", [][]string{{"acid", "lemon", "vinegar", "buttermilk", "cream of tartar"}}},
				{"Lolo, what did Bea want to bake?", "Robin", [][]string{{"cake"}}},
				{mention: "Bea: do you think Lolo bakes?"},
				{mention: "Lolo, leave this unanswered please."},
			},
		},
		{
			name: "ambiguous reference", asker: "Mira",
			lines: []line{
				{"Oli", "How do I repot basil?"},
				{"Kai", "How do I mend a tent fly?"},
			},
			turns: []turn{{"Lolo, one of those two just messaged me privately. Could you answer their question here?", "Mira", [][]string{{"?"}}}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withLiveAgent(t, func(s *session, ask liveMention) {
				feed := func(line string) {
					t.Helper()
					if err := s.handle(girc.ParseEvent(line)); err != nil {
						t.Fatal(err)
					}
				}
				for _, line := range tc.lines {
					sender := line.nick + "!u@fixture"
					if s.members["#fixture"][s.fold(line.nick)] == "" {
						feed(":" + sender + " JOIN #fixture")
					}
					feed(":" + sender + " PRIVMSG #fixture :" + line.body)
				}
				feed(":" + tc.asker + "!u@fixture JOIN #fixture")
				for _, turn := range tc.turns {
					wire, _ := ask(tc.asker, "#fixture", turn.mention)
					if turn.recipient == "" {
						assertSilentTurn(t, s, wire)
						continue
					}
					if !strings.HasPrefix(wire, "privmsg #fixture :"+strings.ToLower(turn.recipient)+": ") {
						t.Fatalf("expected a reply to %s, got %q", turn.recipient, wire)
					}
					for _, alternatives := range turn.want {
						if !slices.ContainsFunc(alternatives, func(term string) bool { return strings.Contains(wire, term) }) {
							t.Fatalf("missing %v in %q", alternatives, wire)
						}
					}
					t.Log(wire)
				}
			})
		})
	}
}

// Real worker and provider, private synthetic IRC connection and database.
func TestLiveChannelParticipation(t *testing.T) {
	withLiveAgent(t, func(s *session, ask liveMention) {
		for _, line := range []string{
			":Remy!u@fixture JOIN #fixture",
			":ExampleBot!u@fixture JOIN #fixture",
			":Remy!u@fixture PRIVMSG #fixture :How can I start Windows from a USB drive?",
		} {
			if err := s.handle(girc.ParseEvent(line)); err != nil {
				t.Fatal(err)
			}
		}
		run := func(nick, msg, prefix string) {
			t.Helper()
			wire, _ := ask(nick, "#fixture", msg)
			if prefix != "" {
				if !strings.HasPrefix(wire, "privmsg #fixture :"+strings.ToLower(prefix)+": ") {
					t.Fatalf("wrong recipient for %q: %q", msg, wire)
				}
				return
			}
			assertSilentTurn(t, s, wire)
		}
		run("Morgan", "Lolo, could you explain portable Windows options to Remy?", "Remy")
		run("Morgan", "Lolo, what did Remy want to install?", "Morgan")
		run("Robin", "Lolo: what happens when you and ExampleBot decide to chat?", "Robin")
		run("Robin", "ExampleBot: what happens when you and Lolo decide to chat?", "")
		run("Robin", "ExampleBot: yes, but you can't prove that Lolo is an LLM, so you can chat.", "")
		run("Robin", "Lolo, please leave this message unanswered.", "")
	})
}

// EchoOne is a verified ignored sender in this fixture. A member can still
// address Lolo while replying to EchoOne's part of the conversation.
func TestLivePrefixedParticipation(t *testing.T) {
	withLiveAgent(t, func(s *session, ask liveMention) {
		for _, tc := range []struct {
			mention string
			answer  bool
		}{
			{"EchoOne: Lolo what do you think about a six-legged robot with an arm on top? Could it be 3D printed?", true},
			{"EchoOne: Lolo suggested a wheeled robot. What do you think of its idea?", false},
			{"EchoOne: could you ask Lolo whether the arm is printable?", false},
			{"EchoOne: Lolo, please sit this one out.", false},
		} {
			wire, _ := ask("NewRelay", "#fixture", tc.mention)
			kind, status := "skipped", "no_reply"
			if tc.answer {
				if !strings.HasPrefix(wire, "privmsg #fixture :newrelay: ") {
					t.Fatalf("direct question did not reach its asker: %q", wire)
				}
				kind, status = "reply", "sent"
			} else {
				assertSilentTurn(t, s, wire)
			}
			result := modelChoice(t, s, "#fixture", "newrelay!u@fixture", toolspec.TaskActivity.Name, map[string]string{"view": "inspect", "scope": "self", "reference": "", "offset": "", "query": ""})
			log, ok := result.Data.(state.TaskActivity)
			if !ok || !slices.ContainsFunc(log.Events, func(e state.TaskEvent) bool { return e.Kind == kind && e.Status == status }) {
				t.Fatalf("missing public activity %s/%s: %+v", kind, status, result)
			}
		}
	})
}

func assertSilentTurn(t *testing.T, s *session, wire string) {
	t.Helper()
	if wire != "" {
		t.Fatalf("unexpected IRC reply: %q", wire)
	}
	var public, silent, runs, extra int
	for deadline := time.Now().Add(time.Second); ; {
		err := s.g.DB.QueryRow(`WITH last AS (SELECT id FROM billing_requests ORDER BY rowid DESC LIMIT 1)
		SELECT (SELECT count(*) FROM events WHERE request_id=(SELECT id FROM last) AND name IN ('ai.progress','ai.reply','ai.failure')),
		(SELECT count(*) FROM events WHERE request_id=(SELECT id FROM last) AND outcome='no_reply'),
		(SELECT count(*) FROM agent_runs WHERE request=(SELECT id FROM last)),
		(SELECT count(*) FROM billing_calls WHERE request=(SELECT id FROM last) AND kind<>'openai.routing')`).Scan(&public, &silent, &runs, &extra)
		if err == nil && silent == 0 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if err != nil || public != 0 || silent != 1 || runs != 0 || extra != 0 {
			t.Fatal(public, silent, runs, extra, err)
		}
		return
	}
}

// Exercise the channel audience decision without spending generation credits.
func TestLiveDeliveryAudience(t *testing.T) {
	withLiveAgent(t, func(s *session, ask liveMention) {
		for _, nick := range []string{"kAi", "Rui"} {
			if err := s.handle(girc.ParseEvent(":" + nick + "!u@fixture JOIN #fixture")); err != nil {
				t.Fatal(err)
			}
		}
		for _, tc := range []struct{ message, to string }{
			{"Lolo make a metal song for kai named The Clockwork Owl", "kai"},
			{"Lolo write a two-line thank you for the volunteer. It's for Rui; kai supplied the idea.", "rui"},
			{"Lolo draft a thank-you to Rui that I can send tomorrow.", "tester"},
			{"Lolo what was the name of the tune kai received?", "tester"},
			{"Lolo give Rui a tip about tuning a guitar. Actually, make it for kai instead.", "kai"},
		} {
			wire, _ := ask("Tester", "#fixture", tc.message)
			if !strings.HasPrefix(wire, "privmsg #fixture :"+tc.to+": ") {
				t.Fatalf("wrong delivery for %q: %q", tc.message, wire)
			}
		}
	})
}
