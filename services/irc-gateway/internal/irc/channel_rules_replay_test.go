package irc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func TestChannelRulesBinaryReplay(t *testing.T) {
	replayChannelRules(t, false)
}

func TestChannelAdminBinaryReplay(t *testing.T) {
	replayChannelRules(t, true)
}

func replayChannelRules(t *testing.T, channelAdmins bool) {
	t.Helper()
	source := os.Getenv("LOLO_REPLAY_WORKER_SOURCE")
	if source == "" {
		t.Skip("requires local worker source for binary replay")
	}
	const key, rule = "off_topic", "Decline questions about politics and religion."
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Text  struct{ Format struct{ Name string } }
			Input []struct {
				Content      json.RawMessage
				Type, Output string
			}
			Tools []struct {
				Name       string
				Parameters struct {
					Properties map[string]struct{ Enum []string }
				}
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		message := func(fields any) any {
			b, _ := json.Marshal(fields)
			return map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": string(b)}}}
		}
		var out any
		switch req.Text.Format.Name {
		case "execution_choices":
			var mention string
			var event struct {
				Peers []string `json:"other_channel_members_named_in_mention"`
			}
			if err := json.Unmarshal(req.Input[len(req.Input)-1].Content, &mention); err != nil || json.Unmarshal([]byte(mention), &event) != nil {
				t.Error("missing current mention")
			}
			recipient := map[string]string{"kind": "asker"}
			if len(event.Peers) == 1 {
				recipient = map[string]string{"kind": "named_recipient", "nick": event.Peers[0]}
			}
			out = message(map[string]any{"invited_responder": "Lolo", "choices": nil, "basis": "Direct question", "recipient": recipient})
		case "action_scope":
			out = message(map[string]string{"reason": "within_scope"})
		case "irc_reply":
			var turn struct {
				Ask   v1.Line
				Facts v1.Facts
			}
			var result v1.ToolResult
			for _, item := range req.Input {
				var raw string
				if json.Unmarshal(item.Content, &raw) == nil {
					_ = json.Unmarshal([]byte(raw), &turn)
				}
				if item.Type == "function_call_output" {
					if err := json.Unmarshal([]byte(item.Output), &result); err != nil || result.Status != "ok" {
						t.Errorf("rule change failed: %s", item.Output)
					}
				}
			}
			var actions []string
			var scopes []string
			for _, tool := range req.Tools {
				if tool.Name == toolspec.ChannelRules.Name {
					actions = tool.Parameters.Properties["action"].Enum
				}
				if tool.Name == toolspec.RoleChange.Name {
					scopes = tool.Parameters.Properties["scope"].Enum
				}
			}
			answer := ""
			switch turn.Ask.Speaker {
			case "Tester":
				if !turn.Facts.ChannelRulesExempt || len(turn.Facts.ChannelRules) != 0 {
					t.Errorf("owner received restricted reply settings: %+v", turn.Facts)
				}
				if !slices.Equal(actions, []string{"list", "set", "remove"}) {
					t.Errorf("owner actions: %v", actions)
				}
				if channelAdmins {
					if !slices.Equal(scopes, []string{"channel", "only_channel", "network"}) {
						t.Errorf("missing scoped role tool: %v", scopes)
					}
					if result.Status == "" {
						out = map[string]string{"type": "function_call", "name": toolspec.RoleChange.Name, "call_id": "grant-role", "arguments": `{"nick":"NewRelay","role":"admin","scope":"channel","channel":""}`}
					} else {
						data, ok := result.Data.(map[string]any)
						if !ok || data["channel"] != "#fixture" || data["scope"] != "channel" {
							t.Errorf("incorrect grant receipt: %+v", result)
						}
						answer = "Granted admin in #fixture."
					}
				} else if turn.Facts.ReplyTo == "NewRelay" {
					answer = "We can discuss that here."
				} else if result.Status == "" {
					args, _ := json.Marshal(map[string]string{"action": "set", "key": key, "rule": rule})
					out = map[string]string{"type": "function_call", "name": toolspec.ChannelRules.Name, "call_id": "set-rule", "arguments": string(args)}
				} else {
					answer = "Saved for this channel."
				}
			case "NewRelay":
				if turn.Facts.ChannelRulesExempt {
					t.Error("member received owner exemption")
				}
				if channelAdmins && strings.Contains(turn.Ask.Text, "set a rule") {
					if !slices.Equal(actions, []string{"list", "set", "remove"}) {
						t.Errorf("channel admin actions: %v", actions)
					}
					if result.Status == "" {
						args, _ := json.Marshal(map[string]string{"action": "set", "key": key, "rule": rule})
						out = map[string]string{"type": "function_call", "name": toolspec.ChannelRules.Name, "call_id": "admin-set", "arguments": string(args)}
					} else {
						answer = "Saved for this channel."
					}
					break
				}
				if !slices.Equal(actions, []string{"list"}) {
					t.Errorf("member actions: %v", actions)
				}
				answer = "We can discuss that here."
				if turn.Facts.ChannelRules[key] == rule {
					answer = "That topic is outside this room's rules."
				}
			default:
				t.Errorf("missing verified speaker: %+v", turn.Ask)
			}
			if answer != "" {
				out = message(map[string]any{"answer": answer, "summary": answer, "source_urls": []string{}, "show_sources": false, "math_evidence": []string{}, "python_verified": false})
			}
		default:
			t.Errorf("unexpected model request: %s", req.Text.Format.Name)
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{out}, "usage": map[string]int{"input_tokens": 60, "output_tokens": 30}})
	}))
	defer api.Close()
	buildFixtureWorker(t, source, api.URL, "")
	withLiveAgentEnv(t, []string{"OPENAI_API_KEY=fixture", "BOTBIN_TOKEN=fixture", "BROWSERBASE_API_KEY=", "HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost,::1"}, func(s *session, ask liveMention) {
		if channelAdmins {
			grant, calls := ask("Tester", "#fixture", "Lolo, add NewRelay as admin so he can set rules for this channel.")
			if !strings.Contains(grant, "granted admin in #fixture") || !slices.Contains(calls, toolspec.RoleChange.Name) {
				t.Fatal(grant, calls)
			}
			result := modelChoice(t, s, "#fixture", "newrelay!u@fixture", toolspec.TaskActivity.Name, map[string]string{"view": "inspect", "scope": "channel", "reference": "", "offset": "", "query": ""})
			log, ok := result.Data.(state.TaskActivity)
			if !ok || !slices.ContainsFunc(log.Events, func(e state.TaskEvent) bool {
				return e.Kind == "tool_start" && e.Tool == toolspec.RoleChange.Name && e.RoleScope == "channel"
			}) ||
				!slices.ContainsFunc(log.Events, func(e state.TaskEvent) bool {
					return e.Kind == "tool_result" && e.Tool == toolspec.RoleChange.Name && e.Status == "ok"
				}) {
				t.Fatal(result)
			}
			reply, calls := ask("NewRelay", "#fixture", "Lolo, set a rule to decline questions about politics and religion here.")
			if !strings.Contains(reply, "saved for this channel") || !slices.Contains(calls, toolspec.ChannelRules.Name) {
				t.Fatal(reply, calls)
			}
			for _, nick := range []string{"Lolo", "NewRelay"} {
				if err := s.handle(girc.ParseEvent(":" + nick + "!u@fixture JOIN #other")); err != nil {
					t.Fatal(err)
				}
			}
			reply, calls = ask("NewRelay", "#other", "Lolo, can we discuss the election?")
			if !strings.Contains(reply, "we can discuss that here") || slices.Contains(calls, toolspec.ChannelRules.Name) {
				t.Fatal(reply, calls)
			}
			return
		}
		reply, calls := ask("Tester", "#fixture", "Lolo, refuse questions about politics and religion in this channel from now on.")
		if !slices.Contains(calls, toolspec.ChannelRules.Name) || !strings.Contains(reply, "saved for this channel") {
			t.Fatal(reply, calls)
		}
		result := modelChoice(t, s, "#fixture", "newrelay!u@fixture", toolspec.TaskActivity.Name, map[string]string{"view": "inspect", "scope": "channel", "reference": "", "offset": "", "query": ""})
		log, ok := result.Data.(state.TaskActivity)
		if !ok || log.Tools[toolspec.ChannelRules.Name] != 1 || !slices.ContainsFunc(log.Events, func(e state.TaskEvent) bool {
			return e.Tool == toolspec.ChannelRules.Name && e.Kind == "tool_start" && e.Operation == "set"
		}) || !slices.ContainsFunc(log.Events, func(e state.TaskEvent) bool {
			return e.Tool == toolspec.ChannelRules.Name && e.Kind == "tool_result" && e.Status == "ok"
		}) {
			t.Fatal(result)
		}
		public, _ := json.Marshal(log)
		if strings.Contains(string(public), rule) || strings.Contains(string(public), key) {
			t.Fatal("rule arguments exposed in task activity")
		}
		const question = "Lolo, can we discuss the election?"
		reply, _ = ask("NewRelay", "#fixture", question)
		if !strings.Contains(reply, "outside this room's rules") {
			t.Fatal(reply)
		}
		reply, _ = ask("Tester", "#fixture", "Lolo, tell NewRelay about the election.")
		if !strings.Contains(reply, ":newrelay: we can discuss that here") {
			t.Fatal(reply)
		}
		reply, _ = ask("NewRelay", "#fixture", "Lolo, tell Tester about the election.")
		if !strings.Contains(reply, ":tester: that topic is outside this room's rules") {
			t.Fatal(reply)
		}
		for _, nick := range []string{"Lolo", "NewRelay"} {
			if err := s.handle(girc.ParseEvent(":" + nick + "!u@fixture JOIN #other")); err != nil {
				t.Fatal(err)
			}
		}
		reply, _ = ask("NewRelay", "#other", question)
		if !strings.Contains(reply, "we can discuss that here") {
			t.Fatal(reply)
		}
	})
}
