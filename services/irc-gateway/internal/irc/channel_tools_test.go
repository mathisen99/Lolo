package irc

import (
	"context"
	"encoding/json"
	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"strings"
	"testing"
	"time"
)

func TestLocalCalendar(t *testing.T) {
	loc, err := location("")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		day   string
		hours int
	}{{"2026-03-29", 23}, {"2026-10-25", 25}} {
		d, err := boundary(tc.day, loc, time.Now())
		if err != nil || d.AddDate(0, 0, 1).Sub(d) != time.Duration(tc.hours)*time.Hour {
			t.Fatal(tc, d, err)
		}
	}
	now := time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC)
	if got := localNow(now); !strings.Contains(got, "Friday 2027-01-01") || !strings.Contains(got, "+02:00") {
		t.Fatal(got)
	}
	d, _ := boundary("yesterday", loc, now)
	if d.Format("2006-01-02") != "2026-12-31" {
		t.Fatal(d)
	}
	if clockTool(now, "Mars/Olympus").Status != "unknown_timezone" {
		t.Fatal("invalid timezone accepted")
	}
}

func TestScopedLiveTools(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{outgoing: make(chan string, 4)}, "test")
	s.ready = true
	s.ai = newAI(context.Background())
	key := "#test-room"
	mask := "mathisen!i@right"
	s.info[key] = &channelInfo{}
	s.members[key] = map[string]string{"mathisen": mask, "mira": "mira!i@home"}
	s.display(key, "Mira")
	if _, err := g.DB.Exec("INSERT INTO users VALUES(?,?,'owner')", g.DB.Network, mask); err != nil {
		t.Fatal(err)
	}
	q := &question{ctx: context.Background(), key: key, mask: mask, nick: "Mathisen", room: s.info[key], started: time.Now(), request: v1.Request{ID: "active", Tools: true, Channel: key}}
	s.ai.active[q.request.ID] = q
	call := func(name string, args map[string]string) chan v1.ToolResult {
		t.Helper()
		q.toolCount = 0
		b, _ := json.Marshal(args)
		ch := make(chan v1.ToolResult, 1)
		s.toolLookup(lookup{q.ctx, v1.ToolCall{RequestID: q.request.ID, Name: name, Arguments: b}, ch})
		return ch
	}
	wantsOwner := func(want bool) {
		r := <-call(toolspec.Owner.Name, map[string]string{})
		if r.Data.(map[string]any)["asker_is_owner"] != want {
			t.Fatal(r)
		}
	}
	wantsOwner(true)
	result := call(toolspec.Whois.Name, map[string]string{"nick": "OffChannel"})
	if cmd := <-s.w.outgoing; cmd != "WHOIS OffChannel" {
		t.Fatal(cmd)
	}
	for _, raw := range []string{":s 311 Lolo OffChannel ident hidden.example * :IRC regular", ":s 330 Lolo Another NOT_THIS_ACCOUNT :account", ":s 330 Lolo OffChannel Example :account", ":s 318 Lolo OffChannel :done"} {
		s.whoisNumeric(girc.ParseEvent(raw))
	}
	r := <-result
	b, _ := json.Marshal(r)
	if r.Status != "ok" || !strings.Contains(string(b), "Example") || strings.Contains(string(b), "hidden.example") || strings.Contains(string(b), "NOT_THIS") {
		t.Fatal(string(b))
	}
	q.mask = "mathisen!i@other"
	s.members[key]["mathisen"] = q.mask
	wantsOwner(false)
	if (<-call(toolspec.Whois.Name, map[string]string{"nick": "OffChannel"})).Status != "not_permitted" {
		t.Fatal("nick reuse granted network-wide lookup")
	}
	if (<-call(toolspec.Whois.Name, map[string]string{"nick": "Mira,Other"})).Status != "invalid_nick" {
		t.Fatal("multiple nicks accepted")
	}
	result = call(toolspec.Whois.Name, map[string]string{"nick": "Mira"})
	<-s.w.outgoing
	s.expireWhois(time.Now().Add(time.Minute))
	if (<-result).Status != "timeout" {
		t.Fatal("missing timeout")
	}
	room := <-call(toolspec.Room.Name, map[string]string{"nick": "", "after": ""})
	fields := room.Data.(map[string]any)
	if fields["roster_complete"] != false || fields["members"].([]string)[1] != "Mira" {
		t.Fatal(fields)
	}
	args := map[string]string{"scope": "channel", "keywords": "", "speaker": "Mira", "from": "", "through": "", "zone": ""}
	if (<-call(toolspec.History.Name, args)).Status != "topic_or_date_required" {
		t.Fatal("third-party profile lookup allowed")
	}
	delete(s.ai.active, q.request.ID)
	if (<-call(toolspec.Owner.Name, map[string]string{})).Status != "request_unavailable" {
		t.Fatal("stale request allowed")
	}
}
