package irc

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func TestPasteFollowupBinaryChannelReplay(t *testing.T) {
	source := os.Getenv("LOLO_REPLAY_FILES_WORKER_SOURCE")
	if source == "" {
		t.Skip("requires local worker source for isolated binary replay")
	}
	const viewer = "https://botbin.net/paste/AbcDeF123456"
	const typo = "https://botbin.net/paste/AbcDef123456"
	var calls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input  json.RawMessage
			Choice string `json:"tool_choice"`
		}
		if r.URL.Path != "/responses" || json.NewDecoder(r.Body).Decode(&req) != nil {
			t.Error("unexpected model request")
			w.WriteHeader(400)
			return
		}
		msg := func(fields map[string]any) any {
			b, _ := json.Marshal(fields)
			return map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": string(b)}}}
		}
		var output any
		switch calls.Add(1) {
		case 1:
			output = msg(map[string]any{"invited_responder": "Lolo", "choices": nil, "basis": "direct", "recipient": map[string]string{"kind": "asker"}})
		case 2:
			if !strings.Contains(string(req.Input), viewer) {
				t.Error("missing original paste")
			}
			args, _ := json.Marshal(map[string]string{"url": viewer, "mode": "raw", "cursor": "", "find": ""})
			output = map[string]string{"type": "function_call", "call_id": "read", "name": toolspec.Page.Name, "arguments": string(args)}
		case 3:
			if !strings.Contains(string(req.Input), "inversion table") {
				t.Error("missing successful read")
			}
			output = msg(map[string]any{"answer": "The source builds an inversion table. " + typo, "summary": "Source " + typo, "source_urls": []string{}, "show_sources": false})
		case 4:
			if req.Choice != "none" || !strings.Contains(string(req.Input), typo) || !strings.Contains(string(req.Input), viewer) {
				t.Error("revision lost evidence or permits another action")
			}
			output = msg(map[string]any{"answer": "The source builds an inversion table. [blocks.py](" + viewer + ")", "summary": "Source " + viewer, "source_urls": []string{viewer}, "show_sources": true})
		default:
			t.Error("unexpected extra call")
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{output}, "usage": map[string]int{"input_tokens": 60, "output_tokens": 25}})
	}))
	defer api.Close()
	init := fmt.Sprintf(`g.inspectSource = func(_ context.Context, link string, _ bool, _ string)(publicweb.Sample,error){if link!=%q{return publicweb.Sample{},context.Canceled};return publicweb.Sample{Text:"Build an inversion table"},nil}`, viewer)
	buildFixtureWorker(t, source, api.URL, init)
	withLiveAgentEnv(t, []string{"OPENAI_API_KEY=fixture", "BOTBIN_TOKEN=fixture", "BROWSERBASE_API_KEY=", "HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost,::1"}, func(s *session, ask liveMention) {
		db := s.g.DB
		if _, err := db.Exec("DELETE FROM tool_policy WHERE network=? AND rule=?", db.Network, toolspec.Page.Name); err != nil {
			t.Fatal(err)
		}
		before := time.Now().Add(-8 * time.Minute)
		s.remember("#fixture", "lolo", "", before, v1.Line{Speaker: "Lolo", Person: "bot", MessageID: "old", Time: before.UTC().Format(time.RFC3339Nano), Text: "Save " + viewer + " as blocks.py"})
		answer, _ := ask("Tester", "#fixture", "Lolo, does blocks.py build a table of invertible glyphs? Check the published source.")
		if calls.Load() != 4 || strings.Count(answer, strings.ToLower(viewer)) != 1 || strings.Contains(answer, "could not confirm") {
			t.Fatal(calls.Load(), answer)
		}
		result := modelChoice(t, s, "#fixture", "tester!u@fixture", toolspec.TaskActivity.Name, map[string]string{"view": "inspect", "scope": "self", "query": "", "reference": "", "offset": ""})
		log, ok := result.Data.(state.TaskActivity)
		data, _ := json.Marshal(log)
		if !ok || log.ProviderCalls != 4 || log.ToolStarts != 1 || log.Tools[toolspec.Page.Name] != 1 || strings.Contains(string(data), "botbin.net") {
			t.Fatal("wrong public activity", result)
		}
		var link string
		if err := db.QueryRow("SELECT body FROM memory WHERE room='#fixture' AND person='bot' ORDER BY id DESC LIMIT 1").Scan(&link); err != nil || !strings.Contains(link, viewer) || strings.Contains(link, typo) {
			t.Fatal("wrong case-sensitive viewer", link, err)
		}
	})
}

// Script only the model and publisher. Four real output handles are uploaded in a
// different order from their captions and one publish is retried in the same turn.
func TestFileLinksBinaryChannelReplay(t *testing.T) {
	source, venv := os.Getenv("LOLO_REPLAY_FILES_WORKER_SOURCE"), os.Getenv("LOLO_TEST_VENV")
	if source == "" || venv == "" {
		t.Skip("requires a worker checkout and the local Python sandbox")
	}
	names := []string{"village.png", "candles.png", "flag.png", "cottage.png"}
	url := func(name string) string {
		return "https://botbin.net/paste/" + strings.TrimSuffix(name, ".png") + "Example"
	}
	var uploads, step, round atomic.Int32
	pub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, h, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			http.Error(w, "missing", 400)
			return
		}
		defer f.Close()
		uploads.Add(1)
		if step.Load() == 2 && h.Filename == "flag.png" {
			http.Error(w, "fixture upload declined", 422)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"viewer_url": url(h.Filename)})
	}))
	defer pub.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Text  struct{ Format struct{ Name string } }
			Input []struct{ Type, Output string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		msg := func(a any) any {
			b, _ := json.Marshal(a)
			return map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": string(b)}}}
		}
		final := func(a string) any {
			return msg(map[string]any{"answer": a, "summary": a, "source_urls": []string{}, "show_sources": false, "python_verified": false, "math_evidence": []string{}, "work_remaining": false})
		}
		call := func(d toolspec.Definition, id string, args map[string]string) any {
			b, _ := json.Marshal(args)
			return map[string]string{"type": "function_call", "name": d.Name, "call_id": id, "arguments": string(b)}
		}
		var out []any
		switch req.Text.Format.Name {
		case "execution_choices":
			out = []any{msg(map[string]any{"invited_responder": "Lolo", "choices": nil, "basis": "direct", "recipient": map[string]string{"kind": "asker"}})}
		case "action_scope":
			out = []any{msg(map[string]string{"reason": "within_scope"})}
		case "irc_reply":
			n := round.Add(1)
			handles := map[string]string{}
			refs := map[string]string{}
			var last string
			for _, i := range req.Input {
				if i.Type != "function_call_output" {
					continue
				}
				last = i.Output
				var v struct {
					Data struct{ Name, Reference, Handle string }
				}
				if json.Unmarshal([]byte(last), &v) == nil {
					if v.Data.Handle != "" {
						handles[v.Data.Name] = v.Data.Handle
					}
					if v.Data.Reference != "" {
						refs[v.Data.Name] = v.Data.Reference
					}
				}
			}
			switch {
			case step.Load() == 3 && n == 1:
				out = []any{call(toolspec.TaskActivity, "inspect", map[string]string{"view": "inspect", "scope": "self", "query": "", "reference": "", "offset": "0"})}
			case step.Load() == 3:
				var v struct{ Data state.TaskActivity }
				err := json.Unmarshal([]byte(last), &v)
				if err != nil || v.Data.Tools[toolspec.Files.Name] < 4 || strings.Contains(last, "/outputs/") {
					t.Error("wrong public file activity", last)
				}
				out = []any{final("Activity checked.")}
			case n == 1:
				for i, name := range names {
					out = append(out, call(toolspec.Files, fmt.Sprint("gen", i), map[string]string{"action": "generate", "name": name, "source": "", "code": "from PIL import Image\nImage.new('RGB',(2,2)).save('/outputs/result',format='PNG')"}))
				}
			case n == 2:
				for i, index := range []int{2, 0, 3, 1, 2} {
					name := names[index]
					if handles[name] == "" {
						t.Error("missing generated file", name)
					}
					out = append(out, call(toolspec.Files, fmt.Sprint("pub", i), map[string]string{"action": "publish", "source": handles[name], "name": "", "code": ""}))
				}
			case n == 3:
				var parts []string
				for _, name := range names {
					ref := refs[name]
					if step.Load() == 2 && name == "flag.png" {
						if ref != "" {
							t.Error("failed upload has a reference")
						}
						ref = "[[file:99]]"
					}
					if ref == "" {
						t.Error("missing file reference", name)
					}
					if step.Load() == 1 && name == "flag.png" {
						ref = "https://botbin.net/paste/mistypedFlag"
					}
					parts = append(parts, strings.TrimSuffix(name, ".png")+" "+ref)
				}
				out = []any{final(strings.Join(parts, " · "))}
			default:
				t.Error("unexpected model round", n)
				http.Error(w, "unexpected", 400)
				return
			}
		default:
			t.Error("unexpected model request", req.Text.Format.Name)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": out, "usage": map[string]int{"input_tokens": 60, "output_tokens": 30}})
	}))
	defer api.Close()
	buildFixtureWorker(t, source, api.URL, "", fixtureReplacement{"internal/features/botbin/upload.go", `"https://botbin.net/upload"`, fmt.Sprintf("%q", pub.URL)})
	withLiveAgentEnv(t, []string{"OPENAI_API_KEY=fixture", "BOTBIN_TOKEN=fixture", "BROWSERBASE_API_KEY=", "LOLO_PYTHON_VENV=" + venv, "HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost,::1"}, func(s *session, ask liveMention) {
		if _, err := s.g.DB.Exec("DELETE FROM tool_policy WHERE network=? AND rule IN (?,?)", s.g.DB.Network, toolspec.Files.Name, toolspec.Python.Name); err != nil {
			t.Fatal(err)
		}
		for i := range 3 {
			step.Store(int32(i))
			round.Store(0)
			answer, _ := ask("Tester", "#fixture", "Lolo make four labeled PNG slides and publish each one.")
			for _, name := range names {
				label := strings.TrimSuffix(name, ".png")
				if i == 2 && name == "flag.png" {
					if strings.Contains(answer, strings.ToLower(url(name))) || strings.Contains(answer, name) {
						t.Fatal(answer)
					}
					continue
				}
				if i > 0 {
					label = name
				}
				u := strings.ToLower(url(name))
				if !strings.Contains(answer, label+" "+u) || strings.Count(answer, u) != 1 {
					t.Fatal("caption or receipt", answer)
				}
			}
			if strings.Contains(answer, "[[file:") || strings.Contains(answer, "unconfirmed") || strings.Count(answer, "privmsg #fixture") > 3 || uploads.Load() != int32(4*(i+1)) {
				t.Fatal(answer, uploads.Load())
			}
		}
		step.Store(3)
		round.Store(0)
		answer, _ := ask("Tester", "#fixture", "Lolo show the activity for my previous request.")
		if !strings.Contains(answer, "activity checked") {
			t.Fatal(answer)
		}
	})
}
