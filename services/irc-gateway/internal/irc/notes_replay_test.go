package irc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"lolo.local/contracts/toolspec"
	"lolo.local/irc-gateway/internal/state"
)

func TestNotesBinaryChannelReplay(t *testing.T) {
	source := os.Getenv("LOLO_REPLAY_WORKER_SOURCE")
	if source == "" {
		t.Skip("requires local worker source for binary replay")
	}
	const body = "Bring the book club map."
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Text  struct{ Format struct{ Name string } }
			Input []struct{ Type, Output string }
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
			out = message(map[string]any{"invited_responder": "Lolo", "choices": nil, "basis": "Direct request", "recipient": map[string]string{"kind": "asker"}})
		case "irc_reply":
			out = map[string]string{"type": "function_call", "name": "manage_notes", "call_id": "read-notes", "arguments": `{"action":"list","scope":"personal","channel":"","id":"","text":""}`}
			for _, item := range req.Input {
				if item.Type != "function_call_output" {
					continue
				}
				var result struct {
					Status string
					Data   state.NotePage
				}
				if err := json.Unmarshal([]byte(item.Output), &result); err != nil || result.Status != "ok" || len(result.Data.Notes) != 1 {
					t.Errorf("unexpected note result: %s", item.Output)
					http.Error(w, "bad fixture result", http.StatusBadRequest)
					return
				}
				n := result.Data.Notes[0]
				if n.Channel != "#bookclub" || n.Text != body {
					t.Error(n)
				}
				out = message(map[string]any{"answer": n.Text, "summary": n.Text, "source_urls": []string{}, "show_sources": false, "math_evidence": []string{}, "python_verified": false})
			}
		default:
			t.Error("unexpected request", req.Text.Format.Name)
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{out}, "usage": map[string]int{"input_tokens": 60, "output_tokens": 30}})
	}))
	defer api.Close()
	buildFixtureWorker(t, source, api.URL, "")
	withLiveAgentEnv(t, []string{"OPENAI_API_KEY=fixture", "BOTBIN_TOKEN=fixture", "HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost,::1"}, func(s *session, ask liveMention) {
		const mask = "newrelay!u@fixture"
		if _, err := s.g.DB.ChangeNote(t.Context(), "#bookclub", mask, "personal", "save", body, "earlier", 0); err != nil {
			t.Fatal(err)
		}
		reply, calls := ask("NewRelay", "#fixture", "Lolo list all my notes")
		if !slices.Contains(calls, toolspec.Notes.Name) || reply != "privmsg #fixture :newrelay: "+strings.ToLower(body) {
			t.Fatal(reply, calls)
		}
		result := modelChoice(t, s, "#fixture", mask, toolspec.TaskActivity.Name, map[string]string{"view": "inspect", "scope": "self", "query": "", "reference": "", "offset": ""})
		log, ok := result.Data.(state.TaskActivity)
		if !ok || log.Tools[toolspec.Notes.Name] != 1 || !slices.ContainsFunc(log.Events, func(e state.TaskEvent) bool {
			return e.Tool == toolspec.Notes.Name && e.Kind == "tool_start" && e.Operation == "list"
		}) || !slices.ContainsFunc(log.Events, func(e state.TaskEvent) bool {
			return e.Tool == toolspec.Notes.Name && e.Kind == "tool_result" && e.Status == "ok"
		}) {
			t.Fatalf("missing note lookup activity: %+v", result)
		}
		public, _ := json.Marshal(log)
		if strings.Contains(string(public), body) || strings.Contains(string(public), "#bookclub") {
			t.Fatalf("private note details in task activity: %s", public)
		}
	})
}
