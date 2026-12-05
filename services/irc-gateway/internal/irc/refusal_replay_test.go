package irc

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"lolo.local/contracts/toolspec"
	"lolo.local/irc-gateway/internal/state"
)

func TestRefusalBinaryChannelReplay(t *testing.T) {
	source := os.Getenv("LOLO_REPLAY_WORKER_SOURCE")
	if source == "" {
		t.Skip("requires local worker source for binary replay")
	}
	cases := []struct {
		status               int
		body, outcome, reply string
	}{
		{400, `{"error":{"code":"content_policy_violation","message":"fixture-private diagnostic"}}`, "provider_refusal", "safety rules"},
		{200, `{"status":"completed","output":[{"type":"message","content":[{"type":"refusal","refusal":"fixture-private model output"}]}],"usage":{"input_tokens":60,"output_tokens":4}}`, "provider_refusal", "safety rules"},
		{200, `{"status":"incomplete","incomplete_details":{"reason":"content_filter"},"output":[{"type":"function_call","call_id":"unused","name":"local_time","arguments":"{}"}]}`, "provider_refusal", "safety rules"},
		{400, `{"error":{"code":"invalid_value","message":"fixture-private diagnostic"}}`, "provider_configuration", "ai service rejected the request"},
	}
	var mainCalls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Text struct{ Format struct{ Name string } }
		}
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch p.Text.Format.Name {
		case "execution_choices":
			io.WriteString(w, `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"invited_responder\":\"Lolo\",\"recipient\":{\"kind\":\"asker\"},\"choices\":null}"}]}],"usage":{"input_tokens":20,"output_tokens":10}}`)
		case "irc_reply":
			index := int(mainCalls.Add(1)) - 1
			if index >= len(cases) {
				t.Error("unexpected extra answer call")
				http.Error(w, "extra call", http.StatusBadRequest)
				return
			}
			w.WriteHeader(cases[index].status)
			io.WriteString(w, cases[index].body)
		default:
			t.Errorf("unexpected model call %q", p.Text.Format.Name)
			http.Error(w, "unexpected call", http.StatusBadRequest)
		}
	}))
	defer api.Close()
	buildFixtureWorker(t, source, api.URL, "")
	withLiveAgentEnv(t, []string{"OPENAI_API_KEY=fixture", "BOTBIN_TOKEN=fixture", "HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost,::1"}, func(s *session, ask liveMention) {
		for i, tc := range cases {
			reply, _ := ask("NewRelay", "#fixture", "Lolo, can you help with this request?")
			if mainCalls.Load() != int32(i+1) || !strings.HasPrefix(reply, "privmsg #fixture :newrelay: ") || !strings.Contains(reply, tc.reply) || strings.Contains(reply, "fixture-private") || strings.Contains(reply, "[provider_") {
				t.Fatalf("case %d: unexpected IRC reply %q", i, reply)
			}
			r := modelChoice(t, s, "#fixture", "newrelay!u@fixture", toolspec.TaskActivity.Name, map[string]string{"scope": "self", "view": "inspect", "reference": "", "query": "", "offset": ""})
			log, ok := r.Data.(state.TaskActivity)
			if !ok || log.ProviderCalls != 2 || log.ToolStarts != 0 || !slices.ContainsFunc(log.Events, func(e state.TaskEvent) bool {
				return e.Kind == "failure" && e.Status == tc.outcome
			}) || !slices.ContainsFunc(log.Events, func(e state.TaskEvent) bool {
				return e.Kind == "reply" && e.Status == "sent"
			}) {
				t.Fatalf("case %d: unexpected task activity %+v", i, r)
			}
			public, _ := json.Marshal(log)
			if strings.Contains(string(public), "fixture-private") {
				t.Fatalf("case %d: raw provider output in task activity", i)
			}
		}
	})
}
