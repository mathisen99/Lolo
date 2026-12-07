package irc

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/modelpolicy"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func ownerTargetFixture(t *testing.T) (*session, *question) {
	t.Helper()
	g := fixture(t)
	g.Config.CryptoKey = "fixture"
	s := newSession(g, &wire{outgoing: make(chan string, 40)}, "fixture")
	s.ready = true
	s.ai = newAI(t.Context())
	for _, n := range []string{"Lolo", "Owner", "Player", "Mod"} {
		if err := s.handle(girc.ParseEvent(":" + n + "!id@fixture JOIN #room")); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := g.DB.Exec("INSERT INTO users VALUES(?,?,'owner'),(?,?,'admin')", g.DB.Network, "owner!id@fixture", g.DB.Network, "mod!id@fixture"); err != nil {
		t.Fatal(err)
	}
	q := &question{mask: "owner!id@fixture", nick: "Owner", key: "#room", ctx: t.Context(), started: time.Now(), room: s.info["#room"], tradeIdentityKnown: true, tradeAccount: "owner-account", request: v1.Request{ID: "ask", Channel: "#room", Tools: true}}
	q.models = &questionModels{plan: modelpolicy.Plan{Limits: modelpolicy.OrdinaryLimits()}}
	s.advertiseTools(q)
	s.ai.active[q.request.ID] = q
	return s, q
}

func TestOwnerTargetNotesRemindersAndSettings(t *testing.T) {
	s, q := ownerTargetFixture(t)
	const player = "player!id@fixture"
	notes := func(op, id, body, nick, channel string) v1.ToolResult {
		return executeChoice(t, s, q, toolspec.Notes.Name, map[string]string{"action": op, "id": id, "text": body, "scope": "personal", "channel": channel, "target_nick": nick})
	}
	saved := notes("save", "", "first", "Player", "#other")
	if saved.Status != "ok" {
		t.Fatal(saved)
	}
	id := fmt.Sprint(saved.Data.(map[string]any)["id"])
	for _, check := range []struct {
		r      v1.ToolResult
		status string
		count  int
	}{
		{notes("list", "", "", "Player", ""), "ok", 1},
		{notes("list", "", "", "", ""), "ok", 0},
		{notes("update", id, "changed", "Player", ""), "ok", 1},
		{notes("find", "", "changed", "Player", "#other"), "ok", 1},
		{notes("forget", id, "", "Mod", ""), "note_unavailable", 0},
		{notes("forget", id, "", "Player", ""), "ok", 1},
		{notes("list", "", "", "Nobody", ""), "identity_unavailable", 0},
	} {
		if check.r.Status != check.status || check.r.Count != check.count {
			t.Fatal(check)
		}
	}
	r := executeChoice(t, s, q, toolspec.Reminders.Name, tradeFields(toolspec.Reminders, map[string]string{"target_nick": "Player", "action": "create", "when": "2h", "message": "fixture"}))
	if r.Status != "ok" {
		t.Fatal(r)
	}
	rs, err := s.g.DB.OwnReminders(q.ctx, q.key, player)
	if err != nil || len(rs) != 1 || rs[0].SenderMask != player || rs[0].SenderNick != "Owner for Player" || rs[0].TargetMask != player {
		t.Fatal(rs, err)
	}
	for _, action := range []string{"list", "reschedule", "cancel"} {
		args := tradeFields(toolspec.Reminders, map[string]string{"target_nick": "Player", "action": action})
		if action != "list" {
			args["id"] = fmt.Sprint(rs[0].ID)
		}
		if action == "reschedule" {
			args["when"] = "4h"
		}
		if result := executeChoice(t, s, q, toolspec.Reminders.Name, args); result.Status != "ok" {
			t.Fatal(result)
		}
	}
	if err := s.g.DB.Observe(player); err != nil {
		t.Fatal(err)
	}
	delete(s.members[q.key], "player")
	args := map[string]string{"nick": "Player", "action": "set", "key": "language", "rule": "Use Finnish."}
	if r := executeChoice(t, s, q, toolspec.Preferences.Name, args); r.Status != "ok" {
		t.Fatal(r)
	}
	if prefs, err := s.g.DB.ReplyPreferences(t.Context(), player); err != nil || len(prefs) != 1 {
		t.Fatal(prefs, err)
	}
	if err := s.g.DB.Observe("player!new@fixture"); err != nil {
		t.Fatal(err)
	}
	if r := notes("list", "", "", "Player", ""); r.Status != "identity_unavailable" {
		t.Fatal(r)
	}
	q.explicitMasks = map[string]string{"player": player}
	if r := notes("list", "", "", "Player", ""); r.Status != "ok" {
		t.Fatal(r)
	}
}

func TestOwnerTargetPermissions(t *testing.T) {
	s, q := ownerTargetFixture(t)
	for _, actor := range []string{"mod!id@fixture", "owner!other@fixture", "player!id@fixture"} {
		nick, _, _ := strings.Cut(actor, "!")
		s.members[q.key][nick] = actor
		for _, d := range toolspec.All {
			if !toolspec.UserTarget(d.Name) {
				continue
			}
			r := modelChoice(t, s, q.key, actor, d.Name, tradeFields(d, map[string]string{"target_nick": "Player"}))
			if r.Status != "not_permitted" {
				t.Errorf("%s %s: %s", nick, d.Name, r.Status)
			}
		}
	}
	s.members[q.key]["owner"] = q.mask
	q.membersAtAsk = map[string]string{"player": "player!old@fixture"}
	if _, ok := s.ownerTarget(q, "Player"); ok {
		t.Fatal("target changed identity during generation")
	}
}

func TestOwnerTargetTradeBindsOnlyPlayer(t *testing.T) {
	for _, mode := range []string{"live", "revoked", "changed-target"} {
		t.Run(mode, func(t *testing.T) {
			s, q := ownerTargetFixture(t)
			args := tradeFields(toolspec.TradingGame, map[string]string{"action": "open", "stake": "100", "asset": "BTC", "side": "long", "target_nick": "Player"})
			b, _ := json.Marshal(args)
			out := make(chan v1.ToolResult, 1)
			s.toolLookup(lookup{q.ctx, v1.ToolCall{RequestID: q.request.ID, Phase: "execute", Name: toolspec.TradingGame.Name, CallID: "open", Round: 1, Arguments: b}, out})
			if s.whois["player"] == nil || s.whois["owner"] != nil {
				t.Fatal("missing player WHOIS")
			}
			if mode == "revoked" {
				if _, err := s.g.DB.Exec("UPDATE users SET role='normal' WHERE network=? AND mask=?", s.g.DB.Network, q.mask); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "changed-target" {
				s.members[q.key]["player"] = "player!else@fixture"
			}
			for _, line := range []string{":net 311 Lolo Player id fixture * :Player", ":net 330 Lolo Player PlayerAccount :identified", ":net 318 Lolo Player :done"} {
				if err := s.handle(girc.ParseEvent(line)); err != nil {
					t.Fatal(err)
				}
			}
			r := <-out
			if (r.Status == "ok") != (mode == "live") {
				t.Fatal(r)
			}
			var count int
			wantMembers := 0
			if mode == "live" {
				wantMembers = 1
			}
			if err := s.g.DB.QueryRow("SELECT count(*) FROM paper_members").Scan(&count); err != nil || count != wantMembers {
				t.Fatal(count, err)
			}
			if mode != "live" {
				return
			}
			var account, person string
			if err := s.g.DB.QueryRow("SELECT account,person FROM paper_identities").Scan(&account, &person); err != nil || account != "playeraccount" || person != "player!id@fixture" {
				t.Fatal(account, person, err)
			}
			if err := s.g.DB.Observe(person); err != nil {
				t.Fatal(err)
			}
			delete(s.members[q.key], "player")
			p := executeChoice(t, s, q, toolspec.TradingGame.Name, tradeFields(toolspec.TradingGame, map[string]string{"action": "portfolio", "target_nick": "Player"}))
			if p.Status != "ok" || p.Data.(map[string]any)["total_positions"] != 1 {
				t.Fatal(p)
			}
			if q.newTrader || len(q.newTraderNicks) != 1 || q.mask != "owner!id@fixture" {
				t.Fatal("wrong actor or enrollment receipt")
			}
		})
	}
}

func TestOwnerTargetRecallAndStatus(t *testing.T) {
	s, q := ownerTargetFixture(t)
	const player = "player!id@fixture"
	for _, who := range []string{player, q.mask, "player!other@fixture"} {
		line := v1.Line{Speaker: "speaker", Person: s.g.DB.MemoryPerson(q.key, who), Text: "retained", MessageID: fmt.Sprint("line-", s.g.DB.MemoryPerson(q.key, who))}
		if err := s.g.DB.Remember(q.key, "speaker", "", q.started.Add(-time.Hour), line); err != nil {
			t.Fatal(err)
		}
	}
	args := tradeFields(toolspec.History, map[string]string{"scope": "self", "view": "newest", "target_nick": "Player"})
	b, _ := json.Marshal(args)
	reply := make(chan v1.ToolResult, 1)
	s.toolLookup(lookup{q.ctx, v1.ToolCall{RequestID: q.request.ID, Phase: "execute", Name: toolspec.History.Name, CallID: "history", Round: 1, Arguments: b}, reply})
	select {
	case done := <-s.historyFinished:
		s.finishHistory(done)
	case result := <-reply:
		t.Fatal(result)
	case <-time.After(2 * time.Second):
		t.Fatal("archive did not finish")
	}
	r := <-reply
	data, ok := r.Data.(map[string]any)
	if !ok || r.Status != "ok" || r.Count != 1 || data["verified_role"] != nil || data["excerpts"].([]v1.Line)[0].Person != s.g.DB.MemoryPerson(q.key, player) {
		t.Fatal(r)
	}

	for _, record := range []struct{ id, mask string }{{"owner-request", q.mask}, {"player-request", player}} {
		if err := s.g.DB.BillRequest(record.id, record.mask, q.key, q.started.Add(-time.Minute)); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.g.DB.RequestPage(q.ctx, state.PageRequest{Channel: q.key, Room: q.key, Requester: record.mask, Nick: "Member", Brief: record.id}, record.id, q.started); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		tool string
		args map[string]string
	}{
		{toolspec.TaskActivity.Name, map[string]string{"scope": "self", "view": "list", "query": "", "reference": "", "offset": ""}},
		{toolspec.BotStatus.Name, map[string]string{}},
		{toolspec.PageStatus.Name, map[string]string{"action": "own", "id": ""}},
	} {
		tc.args["target_nick"] = "Player"
		result := executeChoice(t, s, q, tc.tool, tc.args)
		body, _ := json.Marshal(result.Data)
		if result.Status != "ok" || !strings.Contains(string(body), "player-request") || strings.Contains(string(body), "owner-request") {
			t.Fatal(tc.tool, result)
		}
	}
}
