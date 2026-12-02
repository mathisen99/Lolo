package irc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func TestNewsBinaryChannelReplay(t *testing.T) {
	source := os.Getenv("LOLO_REPLAY_NEWS_WORKER_SOURCE")
	if source == "" {
		t.Skip("requires local worker source for isolated binary replay")
	}
	const article = "https://publisher.example/accelerators"
	const query = "local model inference"
	var rounds, embedded atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/embeddings" {
			embedded.Add(1)
			var req struct{ Input []string }
			json.NewDecoder(r.Body).Decode(&req)
			var rows []any
			for i, text := range req.Input {
				v := make([]float64, 512)
				if text == query || strings.Contains(text, "Consumer GPUs") {
					v[0] = 1
				} else {
					v[1] = 1
				}
				rows = append(rows, map[string]any{"index": i, "embedding": v})
			}
			json.NewEncoder(w).Encode(map[string]any{"model": v1.NewsModel, "usage": map[string]int{"prompt_tokens": 12, "total_tokens": 12}, "data": rows})
			return
		}
		if r.URL.Path != "/responses" {
			t.Error("unexpected route", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		var p struct {
			Input json.RawMessage
			Tools []struct{ Name string }
		}
		json.NewDecoder(r.Body).Decode(&p)
		msg := func(v any) any {
			b, _ := json.Marshal(v)
			return map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": string(b)}}}
		}
		call := func(id, name string, params map[string]string) any {
			b, _ := json.Marshal(params)
			return map[string]string{"type": "function_call", "call_id": id, "name": name, "arguments": string(b)}
		}
		var out any
		switch rounds.Add(1) {
		case 1:
			out = msg(map[string]any{"invited_responder": "Lolo", "choices": nil, "basis": "Addressed question", "recipient": map[string]string{"kind": "asker"}})
		case 2:
			found := false
			for _, d := range p.Tools {
				if d.Name == toolspec.NewsArchive.Name {
					found = true
				}
			}
			if !found {
				t.Error("search grant absent")
			}
			out = call("archive", toolspec.NewsArchive.Name, map[string]string{"query": query, "source": "", "days": "7", "limit": "5"})
		case 3:
			if !strings.Contains(string(p.Input), article) || !strings.Contains(string(p.Input), "hybrid") || strings.Contains(string(p.Input), "Private neighbor") {
				t.Error("missing scoped semantic discovery")
			}
			out = call("read", toolspec.Page.Name, map[string]string{"url": article, "mode": "raw", "cursor": "", "find": ""})
		case 4:
			if !strings.Contains(string(p.Input), "Fixture article body confirms the measurement") {
				t.Error("missing opened evidence")
			}
			out = msg(map[string]any{"answer": "The article confirms the measurement.", "summary": "Verified.", "python_verified": false, "math_evidence": []string{}, "source_urls": []string{article}, "show_sources": true})
		default:
			t.Error("unexpected round")
			w.WriteHeader(400)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{out}, "usage": map[string]int{"input_tokens": 80, "output_tokens": 30}})
	}))
	defer api.Close()
	init := `g.inspectSource = func(_ context.Context, link string, _ bool, _ string)(publicweb.Sample,error){if link!="https://publisher.example/accelerators"{return publicweb.Sample{},context.Canceled};return publicweb.Sample{Text:"Fixture article body confirms the measurement"},nil}`
	buildFixtureWorker(t, source, api.URL, init)
	withLiveAgentEnv(t, []string{"OPENAI_API_KEY=fixture", "BOTBIN_TOKEN=fixture", "BROWSERBASE_API_KEY=", "HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost,::1"}, func(s *session, ask liveMention) {
		s.g.Config.NewsDaily = 16000
		db := s.g.DB
		ctx := t.Context()
		if _, e := db.Exec("DELETE FROM tool_policy WHERE network=? AND rule=?", db.Network, toolspec.Page.Name); e != nil {
			t.Fatal(e)
		}
		now := time.Now().Add(-time.Minute)
		for room, title := range map[string]string{"#fixture": "Consumer GPUs accelerate on-device generation", "#private": "Private neighbor"} {
			if e := db.QueueNews(ctx, room, v1.HackerNewsTop, 10, []v1.FeedItem{{ID: "1", Position: 1, URL: article, Title: title}}, now); e != nil {
				t.Fatal(e)
			}
			if _, e := db.ImportNews(ctx); e != nil {
				t.Fatal(e)
			}
		}
		if e := s.g.newsIndex().Index(ctx, now); e != nil {
			t.Fatal(e)
		}
		answer, _ := ask("Tester", "#fixture", "Lolo, what recent coverage helps explain running language models on my own hardware? Please verify the source.")
		if !strings.Contains(answer, article) || !strings.Contains(answer, "measurement") || rounds.Load() != 4 || embedded.Load() != 2 {
			t.Fatal(answer, rounds.Load(), embedded.Load())
		}
		var n int
		if e := db.QueryRow("SELECT count(*) FROM billing_calls b JOIN billing_requests r ON r.id=b.request WHERE r.channel='#fixture' AND b.kind='openai.news_embedding_query' AND b.input=12 AND nano_usd=240").Scan(&n); e != nil || n != 1 {
			t.Fatal(n, e)
		}
		if e := db.QueryRow("SELECT count(*) FROM events WHERE channel='#fixture' AND name='ai.tool_result' AND public_tool=?", toolspec.NewsArchive.Name).Scan(&n); e != nil || n != 1 {
			t.Fatal(n, e)
		}
		var id string
		if e := db.QueryRow("SELECT request_id FROM events WHERE channel='#fixture' AND name='ai.tool_result' AND public_tool=?", toolspec.NewsArchive.Name).Scan(&id); e != nil {
			t.Fatal(e)
		}
		activity, e := db.TaskLog(ctx, state.TaskRef{ID: id}, "#fixture", 0, time.Now())
		if e != nil || activity.Tools[toolspec.NewsArchive.Name] != 1 || activity.ProviderCalls < 2 || activity.InputTokens < 12 {
			t.Fatal(activity, e)
		}
		if _, e = db.Exec("INSERT OR REPLACE INTO tool_policy VALUES(?,?,'off')", db.Network, toolspec.ReadFeed.Name); e != nil {
			t.Fatal(e)
		}
		if s.grants(&question{mask: "tester!u@host"}).Has(toolspec.NewsArchive.Name, "") {
			t.Fatal("feed read permission did not gate archive search")
		}

	})
}

func TestNewsQueryWireLimit(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{outgoing: make(chan string, 16)}, "test")
	s.ready = true
	for _, line := range []string{":Lolo!i@local JOIN #room", ":Reader!u@host JOIN #room"} {
		if e := s.handle(girc.ParseEvent(line)); e != nil {
			t.Fatal(e)
		}
	}
	for n, want := range map[int]string{350: "ok", 512: "ok", 513: "invalid_arguments"} {
		got := modelChoice(t, s, "#room", "reader!u@host", toolspec.NewsArchive.Name, map[string]string{"query": strings.Repeat("x", n), "days": "", "source": "", "limit": ""})
		if got.Status != want {
			t.Fatalf("%d bytes: got %s want %s", n, got.Status, want)
		}
	}
}
