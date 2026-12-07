package irc

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	"lolo.local/irc-gateway/internal/trading"
)

func tradeFields(d toolspec.Definition, values map[string]string) map[string]string {
	a := map[string]string{}
	for k := range d.Fields {
		a[k] = ""
	}
	maps.Copy(a, values)
	return a
}

func TestTradingBinaryChannelReplay(t *testing.T) {
	replayTrading(t, os.Getenv("LOLO_REPLAY_TRADING_WORKER_SOURCE"), false)
}

func TestOwnerTradingBinaryChannelReplay(t *testing.T) {
	replayTrading(t, os.Getenv("LOLO_REPLAY_OWNER_WORKER_SOURCE"), true)
}

func replayTrading(t *testing.T, source string, ownerTarget bool) {
	t.Helper()
	if source == "" {
		t.Skip("requires local worker source for isolated binary replay")
	}
	market, game := toolspec.MarketData, toolspec.TradingGame
	type stepCase struct {
		ask      string
		tool     toolspec.Definition
		args     map[string]string
		evidence string
	}
	steps := []stepCase{
		{"Lolo, how much did Nokia last trade for in Helsinki?", market, map[string]string{"action": "quote", "assets": "Nokia"}, "exchange_time"},
		{"Lolo, put 250 of my play dollars on Nokia going down for two hours. Get me out if it rises 3%.", game, map[string]string{"action": "open", "asset": "Nokia", "stake": "250", "side": "short", "duration": "2h", "stop": "3%"}, "9750.00"},
		{"Lolo, what tools did you use for that position?", toolspec.TaskActivity, map[string]string{"view": "inspect", "scope": "self"}, "recorded_tool_starts"},
		{"Lolo, who is the richest player overall in this room?", game, map[string]string{"action": "standings", "week": "all_time"}, "equity_usd"},
		{"Lolo, what do I have available now?", game, map[string]string{"action": "portfolio"}, "9750.00"},
		{"Lolo, 100 play dollars on Bitcoin going up.", game, map[string]string{"action": "bet", "asset": "Bitcoin", "side": "up", "stake": "100"}, trading.KrakenSource},
		{"Lolo, make that a separate 30-second Ether bet for $200 down.", game, map[string]string{"action": "bet", "asset": "ETH", "side": "down", "duration": "30s", "stake": "200"}, "minimum_seconds"},
		{"Lolo, 200 on Ether slipping over five minutes.", game, map[string]string{"action": "bet", "asset": "ETH", "side": "down", "duration": "5m", "stake": "200"}, "5m0s"},
		{"Lolo, go long Microsoft at 2× with 10% of my available bankroll, limit €320, take profit 5%.", game, map[string]string{"action": "open", "asset": "Microsoft", "side": "long", "stake": "10%", "leverage": "2", "limit": "320", "take_profit": "5%"}, "XGAT"},
		{"Lolo: long ₿, all in, leverage 3x, week", game, map[string]string{"action": "open", "asset": "BTC", "side": "long", "stake": "all", "leverage": "3", "duration": "168h"}, "25515.00"},
		{"Lolo, where can I watch the league in my browser?", game, map[string]string{"action": "scoreboard"}, "https://botbin.net/trading/0123456789abcdef01234567"},
		{"Lolo, how did you get that scoreboard link?", toolspec.TaskActivity, map[string]string{"view": "inspect", "scope": "self"}, `"operation":"scoreboard"`},
		{"Lolo, put another dollar on BTC going down.", game, map[string]string{"action": "bet", "asset": "BTC", "stake": "1", "side": "down"}, "retry_at"},
		{"Lolo, what happened to that last bet request?", toolspec.TaskActivity, map[string]string{"view": "inspect", "scope": "self"}, "game_order_rate_limit"},
	}
	if ownerTarget {
		steps = []stepCase{
			{"Lolo, open a $25 BTC long for Quinn", game, map[string]string{"action": "open", "asset": "BTC", "side": "long", "stake": "25", "target_nick": "Quinn"}, "9975.00"},
			{"Lolo, what did you do for Quinn?", toolspec.TaskActivity, map[string]string{"view": "inspect", "scope": "self"}, `"owner_target":true`},
		}
	}
	var step, round atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input json.RawMessage
			Tools []struct{ Name string }
			Text  struct{ Format struct{ Name string } }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		msg := func(v any) any {
			b, _ := json.Marshal(v)
			return map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": string(b)}}}
		}
		st := steps[step.Load()]
		var output any
		if req.Text.Format.Name == "action_scope" {
			output = msg(map[string]string{"reason": "within_scope"})
		} else {
			switch round.Add(1) {
			case 1:
				output = msg(map[string]any{"invited_responder": "Lolo", "choices": nil, "basis": "Addressed question", "recipient": map[string]string{"kind": "asker"}})
			case 2:
				if !slices.ContainsFunc(req.Tools, func(d struct{ Name string }) bool { return d.Name == st.tool.Name }) {
					t.Errorf("%s absent from tools", st.tool.Name)
				}
				b, _ := json.Marshal(tradeFields(st.tool, st.args))
				output = map[string]string{"type": "function_call", "call_id": "choice", "name": st.tool.Name, "arguments": string(b)}
			case 3:
				// Look only inside the actual gateway tool output, not earlier dialogue or schema text.
				var items []struct{ Type, Output string }
				if err := json.Unmarshal(req.Input, &items); err != nil {
					t.Error(err)
				}
				var observed string
				for _, item := range items {
					if item.Type == "function_call_output" {
						observed = item.Output
					}
				}
				if !strings.Contains(observed, st.evidence) {
					t.Errorf("%s omitted %s: %s", st.tool.Name, st.evidence, observed)
				}
				if st.tool.Name == toolspec.TaskActivity.Name && ((st.evidence == "recorded_tool_starts" && !strings.Contains(observed, `"operation":"open"`)) || strings.Contains(observed, "@fixture")) {
					t.Errorf("scoped activity: %s", observed)
				}
				var links []string
				if st.tool.Name == market.Name {
					links = []string{trading.StockSource}
				}
				answer := "Receipt verified."
				if st.evidence == "XGAT" {
					links = []string{trading.TradegateSource}
					answer += " Feed: " + trading.TradegateSource
				}
				output = msg(map[string]any{"answer": answer, "summary": "Verified.", "source_urls": links, "show_sources": true, "python_verified": false, "math_evidence": []string{}})
			default:
				t.Error("unexpected round")
				http.Error(w, "extra call", 400)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{output}, "usage": map[string]int{"input_tokens": 80, "output_tokens": 30}})
	}))
	defer api.Close()
	buildFixtureWorker(t, source, api.URL, "")
	withLiveAgentEnv(t, []string{"OPENAI_API_KEY=fixture", "BOTBIN_TOKEN=fixture", "BROWSERBASE_API_KEY=", "HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost,::1"}, func(s *session, ask liveMention) {
		s.enabled["account-tag"] = true
		if err := s.g.DB.Observe("quinn!u@fixture"); err != nil {
			t.Fatal(err)
		}
		s.g.Config.CryptoKey = "fixture"
		s.g.Config.TradingNetwork = "Rizon"
		s.g.tradingURL.Store("https://botbin.net/trading/0123456789abcdef01234567")
		if _, err := s.g.DB.Exec("INSERT INTO paper_prices VALUES(?,?,?,?,?)", "FI0009000681", time.Now().Add(-16*time.Minute).UnixNano(), 750000000, "XHEL", "EUR"); err != nil {
			t.Fatal(err)
		}
		for idx, st := range steps {
			step.Store(int32(idx))
			round.Store(0)
			nick := "Tester"
			if st.evidence == "retry_at" || st.evidence == "game_order_rate_limit" {
				nick = "NewRelay"
			}
			if st.evidence == "retry_at" {
				for i := range 5 {
					r, err := s.g.marketService().Trade(t.Context(), "#fixture", trading.Player{Mask: "newrelay!u@fixture", Nick: nick}, fmt.Sprintf("prior-%d", i), st.args, time.Now(), true)
					if err != nil || r.Status != "ok" {
						t.Fatal(r, err)
					}
				}
			}
			answer, calls := ask(nick, "#fixture", st.ask)
			if !strings.Contains(answer, "receipt verified") || !slices.Contains(calls, st.tool.Name) {
				t.Fatal(answer, calls)
			}
			if (!ownerTarget && idx == 1 || st.args["target_nick"] == "Quinn") != strings.Contains(answer, "$10,000") {
				t.Fatal("first-action receipt", idx, answer)
			}
			if st.args["target_nick"] == "Quinn" && !strings.Contains(answer, "quinn's paper league account") {
				t.Fatal(answer)
			}
			if st.args["leverage"] == "3" && (strings.Count(answer, "33.33% drop") != 1 || !strings.Contains(answer, "$8505.00 stake")) {
				t.Fatal("missing or repeated leveraged order receipt", answer)
			}
			if st.evidence == "XGAT" {
				if strings.Count(answer, "50% drop from entry") != 1 {
					t.Fatal("missing or repeated risk notice", answer)
				}
				if strings.Count(answer, strings.ToLower(trading.TradegateSource)) != 1 || !strings.Contains(answer, "feed: "+strings.ToLower(trading.TradegateSource)) {
					t.Fatal("stock receipt lost its feed", answer)
				}
				saved, err := s.g.DB.SourcesForAnswer(t.Context(), "#fixture", "", time.Now())
				if err != nil || !slices.Equal(saved.URLs, []string{trading.TradegateSource}) {
					t.Fatal("receipt source unavailable for follow-up", saved.URLs, err)
				}
			}
			if st.args["leverage"] == "3" && strings.Count(answer, trading.CryptoSource) != 1 {
				t.Fatal("omitted crypto feed not restored", answer)
			}
			if !ownerTarget && idx == 0 {
				var n int
				if e := s.g.DB.QueryRow("SELECT count(*) FROM paper_members").Scan(&n); e != nil || n != 0 {
					t.Fatal("market lookup enrolled someone", e, n)
				}
			}
			if !ownerTarget && idx == 0 && !strings.Contains(answer, trading.StockSource) {
				t.Fatal("citation missing in IRC answer", answer)
			}
		}
	})
}

func TestPaperGamePermissionAndNoticeDelivery(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{outgoing: make(chan string, 20), aiOut: make(chan aiPacket, 5)}, "test")
	s.ready = true
	for _, line := range []string{":Lolo!u@host JOIN #room", ":Player!u@host JOIN #room"} {
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	mask := "player!u@host"
	game := toolspec.TradingGame
	if r := modelChoice(t, s, "#room", mask, game.Name, tradeFields(game, map[string]string{"action": "join"})); r.Status != "ok" {
		t.Fatal(r)
	}
	if _, err := g.DB.Exec("INSERT INTO tool_policy VALUES(?,?,'off')", g.DB.Network, game.Name+".open"); err != nil {
		t.Fatal(err)
	}
	if r := modelChoice(t, s, "#room", mask, game.Name, tradeFields(game, map[string]string{"action": "open", "side": "long", "stake": "100", "asset": "NOKIA"})); r.Status != "not_permitted" {
		t.Fatal(r)
	}
	for _, n := range []struct{ room, op, body string }{{"#room", "open", "disabled"}, {"#else", "bet", "outside"}, {"#room", "bet", "round one"}, {"#room", "bet", "round two"}} {
		if _, err := g.DB.Exec("INSERT INTO paper_notices(network,room,person,operation,body) VALUES(?,?,?,?,?)", g.DB.Network, n.room, mask, n.op, n.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.deliverTrades(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	select {
	case packet := <-s.w.aiOut:
		if packet.line != "PRIVMSG #room :round one | round two" {
			t.Fatal(packet.line)
		}
		if err := packet.written(); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("no trade notification")
	}
	var n int
	if err := g.DB.QueryRow("SELECT count(*) FROM paper_notices").Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}
