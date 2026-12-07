package irc

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"strings"
	"testing"
	"time"
)

// Inject the model's structured choice for a verified speaker. There is no
// correspondence between IRC wording and actions in the gateway.
func modelChoice(t *testing.T, s *session, ch, mask, name string, args map[string]string) v1.ToolResult {
	t.Helper()
	nick, _, _ := strings.Cut(mask, "!")
	key := s.fold(ch)
	if s.ai == nil {
		s.ai = newAI(context.Background())
	}
	if s.members[key][s.fold(nick)] != mask {
		t.Fatalf("unverified test speaker %s", nick)
	}
	ctx, cancel := context.WithCancel(s.ai.ctx)
	defer cancel()
	q := &question{tradeIdentityKnown: true, key: key, nick: nick, mask: mask, room: s.info[key], ctx: ctx, stop: cancel, started: time.Now(), request: v1.Request{ID: "fixture", Channel: ch, Tools: true}}
	s.advertiseTools(q)
	s.ai.active[q.request.ID] = q
	defer delete(s.ai.active, q.request.ID)
	return executeChoice(t, s, q, name, args)
}
func executeChoice(t *testing.T, s *session, q *question, name string, a map[string]string) v1.ToolResult {
	t.Helper()
	b, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan v1.ToolResult, 1)
	s.toolLookup(lookup{q.ctx, v1.ToolCall{Phase: "execute", Name: name, Arguments: b, Round: 1, CallID: fmt.Sprint("call", len(q.executions)), RequestID: q.request.ID}, result})
	if name == toolspec.ChannelChange.Name && len(result) == 0 {
		ch := a["channel"]
		s.channelResult(ch, a["action"] == "join", true, "fixture acknowledgement")
	}
	if name == toolspec.MarketData.Name || name == toolspec.ReadFeed.Name || name == toolspec.FeedWatches.Name || name == toolspec.NewsArchive.Name {
		select {
		case done := <-s.marketFinished:
			s.finishMarket(done)
		case done := <-s.newsFinished:
			s.finishNews(done)
		case done := <-s.feedFinished:
			s.finishFeed(done)
		case r := <-result:
			return r
		case <-time.After(5 * time.Second):
			t.Fatal("asynchronous tool timed out")
		}
	}
	return <-result
}
func TestIgnoredListUsesCurrentNetworkAndLiveRole(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{outgoing: make(chan string, 50)}, "test")
	s.ready = true
	key := "#room"
	for _, line := range []string{":Lolo!i@local JOIN #room", ":Boss!i@cloak JOIN #room", ":Mod!u@staff JOIN #room"} {
		if e := s.handle(girc.ParseEvent(line)); e != nil {
			t.Fatal(e)
		}
	}
	_, err := g.DB.Exec("INSERT INTO users VALUES(?,?,'owner'),(?,?,'admin'),(?,?,'ignored'),(?,?,'ignored'),(?,?,'ignored'),('elsewhere','stranger!p@hidden','ignored')", g.DB.Network, "boss!i@cloak", g.DB.Network, "mod!u@staff", g.DB.Network, "echo!i@host1", g.DB.Network, "echo!i@host2", g.DB.Network, "offlinename!a@other")
	if err != nil {
		t.Fatal(err)
	}
	for _, mask := range []string{"boss!i@cloak", "mod!u@staff"} {
		r := modelChoice(t, s, key, mask, toolspec.IgnoreList.Name, map[string]string{"after": ""})
		b, _ := json.Marshal(r)
		if r.Status != "ok" || r.Count != 2 || strings.Contains(string(b), "@") || strings.Contains(string(b), "stranger") || !strings.Contains(string(b), "offlinename") {
			t.Fatal(string(b))
		}
	}
	s.members[key]["boss"] = "boss!i@impostor"
	if r := modelChoice(t, s, key, "boss!i@impostor", toolspec.IgnoreList.Name, map[string]string{"after": ""}); r.Status != "not_permitted" {
		t.Fatal(r)
	}
}
