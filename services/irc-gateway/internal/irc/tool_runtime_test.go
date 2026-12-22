package irc

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/control"
	"lolo.local/irc-gateway/internal/hostops"
	"lolo.local/irc-gateway/internal/state"
)

func TestLiveUptimeSources(t *testing.T) {
	g := fixture(t)
	now := time.Now()
	g.started = now.Add(-time.Hour)
	s := newSession(g, &wire{outgoing: make(chan string, 8)}, "first")
	if _, err := s.register(girc.ParseEvent(":s 001 Lolo :hello")); err != nil {
		t.Fatal(err)
	}
	s.registeredAt = now.Add(-12 * time.Minute)
	data := s.botStatus(now).Data.(map[string]any)
	if data["gateway_uptime_seconds"] != int64(3600) || data["irc_session_seconds"] != int64(720) || data["reconnects_this_run"] != 0 || data["irc_round_trip_ms"] != nil {
		t.Fatal(data)
	}
	buf, err := os.ReadFile("/proc/uptime")
	if err != nil {
		t.Fatal(err)
	}
	ref, err := strconv.ParseFloat(strings.Fields(string(buf))[0], 64)
	if err != nil {
		t.Fatal(err)
	}
	delta := int64(ref) - data["host_uptime_seconds"].(int64)
	if delta < 0 || delta > 1 {
		t.Fatal(data)
	}
	s.lastPong = now
	s.latency = 37 * time.Millisecond
	if s.botStatus(now).Data.(map[string]any)["irc_round_trip_ms"] != int64(37) {
		t.Fatal("measured latency missing")
	}
	// Replacing the worker state has no effect on either clock.
	s.ai = newAI(context.Background())
	if s.botStatus(now).Data.(map[string]any)["irc_session_seconds"] != int64(720) {
		t.Fatal("worker reset the clock")
	}
	s = newSession(g, &wire{outgoing: make(chan string, 8)}, "second")
	if _, err := s.register(girc.ParseEvent(":s 001 Lolo :hello")); err != nil {
		t.Fatal(err)
	}
	data = s.botStatus(time.Now()).Data.(map[string]any)
	if data["reconnects_this_run"] != 1 || data["irc_session_seconds"] != int64(0) || data["gateway_uptime_seconds"].(int64) < 3600 || data["irc_round_trip_ms"] != nil {
		t.Fatal(data)
	}
}

func TestOwnerHostAccess(t *testing.T) {
	s := newSession(fixture(t), &wire{}, "fixture")
	s.ai = newAI(context.Background())
	db := s.g.DB
	if _, err := db.Exec("INSERT INTO users VALUES(?,?,'owner'),(?,?,'admin')", db.Network, "boss!u@home", db.Network, "mod!u@trusted"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetToolRule(state.Actor{Mask: "boss!u@home"}, toolspec.HostBash.Name, "admin"); err != state.ErrInvalidRule {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO tool_policy VALUES(?,?,'normal')", db.Network, toolspec.HostBash.Name); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for i, tc := range []struct {
		nick, mask, agent string
		visible, execute  bool
	}{
		{"Boss", "boss!u@home", "main", true, true}, {"Mod", "mod!u@trusted", "main", false, false}, {"Boss", "boss!u@other", "main", false, false},
		{"Boss", "boss!u@home", "child", true, false}, {"Boss", "boss!u@home", "", true, false},
	} {
		q := &question{ctx: context.Background(), key: "#a", mask: tc.mask, nick: tc.nick, ownerVerified: tc.mask == "boss!u@home", room: &channelInfo{}, started: time.Now(), request: v1.Request{ID: "req", Tools: true},
			models: &questionModels{agents: map[string]int{"main": 0, "child": 1}}}
		s.info[q.key] = q.room
		s.members[q.key] = map[string]string{s.fold(tc.nick): tc.mask}
		s.ai.active[q.request.ID] = q
		s.advertiseTools(q)
		if q.request.ToolAccess.Has(toolspec.HostBash.Name, "") != tc.visible {
			t.Fatal("catalog", tc)
		}
		// A stale or forged advertised grant alone never authorizes the call.
		(*q.request.ToolAccess)[toolspec.HostBash.Name] = []string{}
		ch := make(chan v1.ToolResult, 1)
		req := lookup{q.ctx, v1.ToolCall{Agent: tc.agent, RequestID: "req", CallID: fmt.Sprint(i), Phase: "execute", Round: 1, Name: toolspec.HostBash.Name, Arguments: json.RawMessage(`{"action":"list","input":""}`)}, ch}
		s.toolLookup(req)
		r := <-ch
		if (r.Status == "ok") != tc.execute {
			t.Fatal(tc, r)
		}
		report := req
		report.call.Phase, report.call.CallID, report.call.Status = v1.HostScopeResult, req.call.CallID+"-scope", v1.ActionCheckOutputLimit
		report.call.Arguments = nil
		s.toolLookup(report)
		if r := <-ch; (r.Status == "ok") != tc.execute {
			t.Fatal("scope result", tc, r)
		}
		if _, executed := q.executions[report.call.CallID]; executed {
			t.Fatal("scope result counted as an execution")
		}
		if !tc.execute {
			req.call.CallID += "-shell"
			req.call.Arguments = json.RawMessage(`{"action":"shell","input":"echo owner-only"}`)
			s.toolLookup(req)
			if r := <-ch; r.Status != "not_permitted" {
				t.Fatal(tc, r)
			}
		}
		if tc.execute {
			s.toolLookup(req)
			if (<-ch).Status != "duplicate_or_limit" {
				t.Fatal("same call ID accepted twice")
			}
			if os.Getenv("LOLO_TEST_HOST_RUNTIME") == "1" {
				command := req
				command.call.CallID += "-shell"
				command.call.Arguments = json.RawMessage(`{"action":"shell","input":"printf 'owner shell\\n'\npwd"}`)
				s.toolLookup(command)
				select {
				case done := <-s.hostFinished:
					s.finishHost(done)
				case result := <-ch:
					t.Fatal(result)
				case <-time.After(5 * time.Second):
					t.Fatal("owner shell did not return")
				}
				result := <-ch
				output, ok := result.Data.(hostops.Output)
				if result.Status != "ok" || !ok || !strings.HasPrefix(output.Text, "owner shell\n") {
					t.Fatal(result)
				}
				command.call.CallID += "-repeat"
				s.toolLookup(command)
				if (<-ch).Status != "already_attempted" {
					t.Fatal("shell command accepted twice")
				}
			}
			s.members[q.key]["boss"] = "boss!u@changed"
			s.toolLookup(req)
			if (<-ch).Status != "request_unavailable" {
				t.Fatal("stale membership")
			}
		}
	}
}

func TestHostOutputFilters(t *testing.T) {
	trace := control.New("a-local-fixture-secret")
	for _, s := range []string{"header\npassword: fixture_value", "value: a-local-fixture-secret", "-----BEGIN PRIVATE KEY-----\npayload", "note\x00value", "PASS fixture-value"} {
		out := hostops.Output{Text: s}
		cleanHostOutput(trace, &out)
		if !out.Withheld || out.Text != "" {
			t.Fatal("sensitive text released")
		}
	}
	out := hostops.Output{Text: "Partial", Truncated: true}
	cleanHostOutput(trace, &out)
	if !out.Withheld {
		t.Fatal(out)
	}
	out = hostops.Output{Text: "/home/user\navailable 6\npartial", Truncated: true}
	cleanHostOutput(trace, &out)
	if out.Withheld || out.Text != "/home/user\navailable 6" {
		t.Fatal(out)
	}
	out = hostops.Output{Text: "used available\nMem:  2  6\n", Exit: 0}
	cleanHostOutput(trace, &out)
	if out.Withheld || out.Text != "used available\nMem:  2  6" {
		t.Fatal(out)
	}
}
