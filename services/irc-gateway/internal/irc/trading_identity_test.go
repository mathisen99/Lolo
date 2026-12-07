package irc

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func TestWalletAccountDoesNotGrantOwnerAccess(t *testing.T) {
	g := fixture(t)
	g.Config.CryptoKey = "fixture"
	w := &testWorker{calls: make(chan modelCall, 2)}
	g.Worker = w
	g.toolRequests = make(chan lookup)
	s := newSession(g, &wire{outgoing: make(chan string, 30), aiOut: make(chan aiPacket, 5)}, "test")
	s.ready = true
	s.enabled["account-tag"] = true
	s.ai = newAI(t.Context())
	defer s.closeAI()
	feed := func(line string) {
		t.Helper()
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	feed(":Lolo!b@local JOIN #room")
	if _, err := g.DB.Exec("INSERT INTO users VALUES(?,?,'owner')", g.DB.Network, "boss!u@old.example"); err != nil {
		t.Fatal(err)
	}
	ask := func(wire string) (modelCall, *question) {
		feed(wire)
		c := w.nextCall(t)
		return c, s.ai.active[c.q.ID]
	}
	trade := func(q *question, a map[string]string) v1.ToolResult {
		return executeChoice(t, s, q, toolspec.TradingGame.Name, tradeFields(toolspec.TradingGame, a))
	}
	c, q := ask("@account=Boss :Boss!u@old.example PRIVMSG #room :Lolo open a $100 BTC long")
	if !c.q.OwnerBudget || !c.q.ToolAccess.Has(toolspec.HostBash.Name, "") {
		t.Fatal("owner fixture missing owner rights")
	}
	if r := trade(q, map[string]string{"action": "open", "side": "long", "stake": "100", "asset": "BTC"}); r.Status != "ok" {
		t.Fatal(r)
	}
	c.answer <- v1.Reply{Answer: "Position opened."}
	s.completeAI(<-s.ai.events)
	feed(":Boss!u@old.example QUIT :leaving")
	feed(":Guest!u@new.example JOIN #room")
	feed(":Guest!u@new.example NICK :Boss")
	c, q = ask("@account=Boss :Boss!u@new.example PRIVMSG #room :Lolo check my portfolio")
	if c.q.OwnerBudget || c.q.ToolAccess.Has(toolspec.HostBash.Name, "") || c.q.Facts.ChannelRulesExempt {
		t.Fatal("nickname reuse granted owner privileges")
	}
	if r := trade(q, map[string]string{"action": "portfolio"}); r.Status != "ok" || r.Data.(map[string]any)["total_positions"] != 1 {
		t.Fatal(r)
	}
	if r := executeChoice(t, s, q, toolspec.PolicyList.Name, map[string]string{}); r.Status != "not_permitted" {
		t.Fatal("owner-only permission listing", r)
	}
	if r := executeChoice(t, s, q, toolspec.RoleChange.Name, map[string]string{"nick": "Boss", "role": "admin"}); r.Status == "ok" {
		t.Fatal("elevated role")
	}
	if r, err := g.DB.Role(q.mask); err != nil || r != "normal" {
		t.Fatal(r, err)
	}
	c.answer <- v1.Reply{Answer: "One position."}
	s.completeAI(<-s.ai.events)
	feed(":Boss!u@new.example QUIT :leaving")
	c, q = ask("@msgid=conflict;+account=Boss :Boss!u@guest.example PRIVMSG #room :Lolo check my portfolio")
	if r := trade(q, map[string]string{"action": "portfolio"}); r.Status != "game_wallet_recovery_needed" {
		t.Fatal(r)
	}
	c.answer <- v1.Reply{Answer: "Wallet recovery needed."}
	s.completeAI(<-s.ai.events)
	s.tickAI(time.Now())
	packet := <-s.w.aiOut
	s.writtenAI(packet.id)
	_, q = ask(":Boss!u@guest.example PRIVMSG #room :Lolo inspect my last request")
	a := executeChoice(t, s, q, toolspec.TaskActivity.Name, map[string]string{"view": "inspect", "scope": "self", "reference": "conflict", "offset": "", "query": ""})
	log, ok := a.Data.(state.TaskActivity)
	if !ok {
		t.Fatal(a)
	}
	b, _ := json.Marshal(log)
	if !strings.Contains(string(b), "game_wallet_recovery_needed") || strings.Contains(string(b), "@guest.example") {
		t.Fatal(string(b))
	}
}

func TestWalletWhoisChecksSender(t *testing.T) {
	for _, tc := range []struct {
		name, host string
		timeout    bool
		status     string
	}{
		{"matching", "host", false, "ok"}, {"rizon-registered", "host", false, "ok"}, {"mismatch", "elsewhere", false, "game_identity_unavailable"}, {"timeout", "host", true, "game_identity_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := fixture(t)
			if tc.name == "rizon-registered" {
				g.DB.Network = "irc.rizon.net"
			}
			s := newSession(g, &wire{outgoing: make(chan string, 12)}, "test")
			s.ready = true
			s.ai = newAI(t.Context())
			s.handle(girc.ParseEvent(":Lolo!u@here JOIN #room"))
			s.handle(girc.ParseEvent(":Player!u@host JOIN #room"))
			q := &question{key: "#room", mask: "player!u@host", nick: "Player", room: s.info["#room"], ctx: t.Context(), request: v1.Request{ID: "ask", Channel: "#room", Tools: true}}
			s.advertiseTools(q)
			s.ai.active["ask"] = q
			a, _ := json.Marshal(tradeFields(toolspec.TradingGame, map[string]string{"action": "portfolio"}))
			out := make(chan v1.ToolResult, 1)
			s.toolLookup(lookup{q.ctx, v1.ToolCall{RequestID: "ask", Name: toolspec.TradingGame.Name, Arguments: a, CallID: "p", Round: 1, Phase: "execute"}, out})
			if s.whois["player"] == nil {
				t.Fatal("missing WHOIS")
			}
			account := "registered"
			registered := ":net 330 Lolo Player Registered :logged in"
			if tc.name == "rizon-registered" {
				account = "player"
				registered = ":net 307 Lolo Player :is identified"
			}
			if tc.timeout {
				s.expireWhois(time.Now().Add(time.Minute))
			} else {
				for _, l := range []string{fmt.Sprintf(":net 311 Lolo Player u %s * :Player", tc.host), registered, ":net 318 Lolo Player :done"} {
					if err := s.handle(girc.ParseEvent(l)); err != nil {
						t.Fatal(err)
					}
				}
			}
			if r := <-out; r.Status != tc.status {
				t.Fatal(r)
			}
			var n int
			if err := g.DB.QueryRow("SELECT count(*) FROM paper_identities WHERE account=?", account).Scan(&n); err != nil || (n == 1) != (tc.status == "ok") {
				t.Fatal(n, err)
			}
		})
	}
}
