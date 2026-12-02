package irc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"lolo.local/contracts/toolspec"
	"lolo.local/irc-gateway/internal/state"
)

// A scripted provider chooses the source tool. The gateway, worker, IRC writer,
// citation storage and channel activity queries run through their normal paths.
func TestSourceBinaryChannelReplay(t *testing.T) {
	source := os.Getenv("LOLO_REPLAY_WORKER_SOURCE")
	if source == "" {
		t.Skip("set LOLO_REPLAY_WORKER_SOURCE to an ai-worker module directory")
	}
	const sha = "fedcba9876543210fedcba9876543210fedcba98"
	const repo = "https://github.com/mathisen99/Lolo"
	const path = "services/irc-gateway/internal/conversation/history.go"
	t.Setenv("GOFLAGS", "-buildvcs=false -ldflags=-X=lolo.local/ai-worker/internal/features/selfsource.archiveRevision="+sha)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Input []struct {
				CallID string `json:"call_id"`
				Output string `json:"output"`
			}
			Text json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			http.Error(w, "bad request", 400)
			return
		}
		message := func(data any) any {
			b, _ := json.Marshal(data)
			return map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": string(b)}}}
		}
		lookup := func(id, action, query, path string) any {
			args, _ := json.Marshal(map[string]string{"action": action, "query": query, "path": path, "start": ""})
			return map[string]string{"type": "function_call", "name": toolspec.Source.Name, "call_id": id, "arguments": string(args)}
		}
		var out any
		switch {
		case strings.Contains(string(request.Text), "invited_responder"):
			out = message(map[string]any{"invited_responder": "Lolo", "choices": nil, "basis": "Addressed question", "recipient": map[string]string{"kind": "asker"}})
		default:
			var foundRepo bool
			var link string
			for _, in := range request.Input {
				if in.Output == "" {
					continue
				}
				var result struct {
					Status string
					URLs   []string `json:"source_urls"`
					Data   struct {
						Entries []struct {
							Line            int
							Text, Permalink string
						}
					}
				}
				if err := json.Unmarshal([]byte(in.Output), &result); err != nil {
					t.Error(err)
					continue
				}
				if in.CallID == "repo" {
					foundRepo = slices.Equal(result.URLs, []string{repo, repo + "/releases/latest"})
				}
				if in.CallID == "line" && len(result.Data.Entries) == 1 {
					hit := result.Data.Entries[0]
					want := repo + "/blob/" + sha + "/" + path + "#L" + strconv.Itoa(hit.Line)
					if hit.Text != "const RecentLines = 100" || hit.Permalink != want || !slices.Equal(result.URLs, []string{want}) {
						t.Error("incorrect source citation", hit)
					}
					link = hit.Permalink
				}
			}
			switch {
			case link != "":
				out = message(map[string]any{"answer": "The limit is 100 messages.", "summary": "100 messages.", "source_urls": []string{repo, link}, "show_sources": true})
			case foundRepo:
				out = lookup("line", "search", "^const RecentLines =", path)
			default:
				out = lookup("repo", "repository", "", "")
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{out}, "usage": map[string]int{"input_tokens": 80, "output_tokens": 30}})
	}))
	defer api.Close()
	buildFixtureWorker(t, source, api.URL, "")
	withLiveAgentEnv(t, []string{"OPENAI_API_KEY=fixture", "BOTBIN_TOKEN=fixture", "BROWSERBASE_API_KEY=", "HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost,::1"}, func(s *session, ask liveMention) {
		db := s.g.DB
		if _, err := db.Exec("DELETE FROM tool_policy WHERE network=? AND rule=?", db.Network, toolspec.Source.Name); err != nil {
			t.Fatal(err)
		}
		answer, _ := ask("NewRelay", "#fixture", "Lolo, where is your repository, and which line sets your recent-history limit?")
		cited, err := db.SourcesForAnswer(t.Context(), "#fixture", "", time.Now())
		if err != nil || len(cited.URLs) != 2 || cited.URLs[0] != repo || !strings.HasPrefix(cited.URLs[1], repo+"/blob/"+sha+"/"+path+"#L") || !strings.Contains(answer, strings.ToLower(cited.URLs[1])) {
			t.Fatal(answer, cited, err)
		}
		var id string
		if err := db.QueryRow("SELECT id FROM billing_requests WHERE channel='#fixture'").Scan(&id); err != nil {
			t.Fatal(err)
		}
		activity, err := db.TaskLog(t.Context(), state.TaskRef{ID: id}, "#fixture", 0, time.Now())
		if err != nil || activity.Tools[toolspec.Source.Name] != 2 {
			t.Fatal(activity, err)
		}
	})
}
