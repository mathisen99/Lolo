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
			out = message(map[string]any{"invited_responder": "Lolo", "choices": nil, "basis": "Direct question", "recipient": map[string]string{"kind": "asker"}})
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
			for _, tool := range req.Tools {
				if tool.Name == toolspec.ChannelRules.Name {
					actions = tool.Parameters.Properties["action"].Enum
				}
			}
			answer := ""
			switch turn.Ask.Speaker {
			case "Tester":
				if !slices.Equal(actions, []string{"list", "set", "remove"}) {
					t.Errorf("owner actions: %v", actions)
				}
				if result.Status == "" {
					args, _ := json.Marshal(map[string]string{"action": "set", "key": key, "rule": rule})
					out = map[string]string{"type": "function_call", "name": toolspec.ChannelRules.Name, "call_id": "set-rule", "arguments": string(args)}
				} else {
					answer = "Saved for this channel."
				}
			case "NewRelay":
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
