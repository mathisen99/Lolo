package irc

import (
	"testing"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
)

func TestStylometerBulletinIsArchivedWithoutReplyOrTask(t *testing.T) {
	const room = "#robots"
	const sender = "stylometer!fixture@example.invalid"
	const bulletin = "market mid: GSPC 7237.71 | NVDA 130.795 | ARM 151.185"
	g := fixture(t)
	g.DB.Network = "irc.rizon.net"
	t.Setenv("LOLO_RIZON_STYLOMETER_PERSON", g.DB.MemoryPerson(room, sender))
	t.Setenv("LOLO_RIZON_MARKET_RECAP", "true")
	cfg, err := ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	g.Config = cfg
	s := newSession(g, &wire{outgoing: make(chan string, 16)}, "test")
	s.ai = newAI(t.Context())
	s.ready = true
	defer s.closeAI()
	feed := func(line string) {
		t.Helper()
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	feed(":Lolo!i@local JOIN " + room)
	for len(s.w.outgoing) > 0 {
		<-s.w.outgoing
	}
	feed("@msgid=bulletin :" + sender + " PRIVMSG " + room + " :" + bulletin)
	select {
	case line := <-s.w.outgoing:
		t.Fatalf("unsolicited IRC output %q", line)
	default:
	}
	if line, ok := g.DB.Parent(room, "bulletin"); !ok || line.Text != bulletin {
		t.Fatalf("bulletin missing from channel archive: %+v", line)
	}
	result := modelChoice(t, s, room, sender, toolspec.TaskActivity.Name,
		map[string]string{"view": "inspect", "scope": "channel", "reference": "bulletin", "query": "", "offset": ""})
	if result.Status != "task_not_found" {
		t.Fatalf("task activity for an ordinary bulletin: %+v", result)
	}
}
