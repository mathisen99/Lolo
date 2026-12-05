package irc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	v1 "lolo.local/contracts/v1"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"lolo.local/contracts/toolspec"
	"lolo.local/irc-gateway/internal/state"
)

// A scripted model reaches the original cutoff, obtains a host screenshot,
// drafts a partial answer, and retries the same publication. The real worker,
// gateway, tool checks, uploader, database and IRC delivery process the request.
func TestHostImageBinaryChannelReplay(t *testing.T) {
	source := os.Getenv("LOLO_REPLAY_HOST_IMAGE_WORKER_SOURCE")
	if source == "" {
		t.Skip("requires a local worker checkout and the user service manager")
	}
	const viewer = "https://botbin.net/paste/Abcdef123456"
	var raster bytes.Buffer
	if err := png.Encode(&raster, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "screen with spaces.png")
	if err := os.WriteFile(path, raster.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	var uploads atomic.Int32
	publisher := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, header, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			http.Error(w, "file missing", 400)
			return
		}
		defer f.Close()
		b, err := io.ReadAll(f)
		if err != nil || !bytes.Equal(b, raster.Bytes()) || header.Header.Get("Content-Type") != "image/png" || r.FormValue("retention") != "24h" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("incorrect image upload")
		}
		uploads.Add(1)
		json.NewEncoder(w).Encode(map[string]string{"viewer_url": viewer})
	}))
	defer publisher.Close()
	var round atomic.Int32
	var reviewing atomic.Bool
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Text       struct{ Format struct{ Name string } }
			Input      []struct{ Type, Output string }
			ToolChoice json.RawMessage `json:"tool_choice"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		message := func(v any) any {
			b, _ := json.Marshal(v)
			return map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": string(b)}}}
		}
		call := func(d toolspec.Definition, args map[string]string) any {
			b, _ := json.Marshal(args)
			return map[string]string{"type": "function_call", "name": d.Name, "call_id": fmt.Sprintf("call-%d", round.Load()), "arguments": string(b)}
		}
		final := func(s string, remaining bool) any {
			return message(map[string]any{"answer": s, "summary": s, "source_urls": []string{}, "show_sources": false, "math_evidence": []string{}, "python_verified": false, "work_remaining": remaining})
		}
		var last string
		for _, i := range req.Input {
			if i.Type == "function_call_output" {
				last = i.Output
			}
		}
		var out any
		switch req.Text.Format.Name {
		case "execution_choices":
			out = message(map[string]any{"invited_responder": "Lolo", "choices": nil, "basis": "Direct request", "recipient": map[string]string{"kind": "asker"}})
		case "action_scope":
			out = message(map[string]string{"reason": "within_scope"})
		case "irc_reply":
			n := round.Add(1)
			switch {
			case reviewing.Load() && n == 1:
				out = call(toolspec.TaskActivity, map[string]string{"view": "inspect", "scope": "self", "query": "", "reference": "", "offset": "24"})
			case reviewing.Load():
				var res struct{ Data state.TaskActivity }
				err := json.Unmarshal([]byte(last), &res)
				event := func(kind, status string) bool {
					return slices.ContainsFunc(res.Data.Events, func(e state.TaskEvent) bool { return e.Kind == kind && e.Status == status })
				}
				if err != nil || res.Data.Tools[toolspec.HostImage.Name] != 2 || !event("published", "published") || !event("reply", "sent") || strings.Contains(last, path) {
					t.Error("wrong public task activity", last)
				}
				out = final("The image was published and delivered.", false)
			case n < 12:
				out = call(toolspec.Clock, map[string]string{"zone": "UTC"})
			case n == 12:
				out = call(toolspec.HostShell, map[string]string{"action": "shell", "input": "printf '%s\\n' '" + strings.ReplaceAll(path, "'", "'\\''") + "'"})
			case n == 13:
				if !strings.Contains(last, path) {
					t.Error("missing host result", last)
				}
				out = final("The screenshot is ready on the host.", true)
			case n == 14 || n == 15:
				if string(req.ToolChoice) == `"none"` {
					t.Error("tools closed before delivery")
				}
				out = call(toolspec.HostImage, map[string]string{"path": path})
			case n == 16:
				if !strings.Contains(last, viewer) {
					t.Error("missing receipt", last)
				}
				out = final("Here is the screenshot.", false)
			default:
				t.Error("unexpected reply round", n)
				http.Error(w, "extra call", 400)
				return
			}
		default:
			t.Error("unexpected API call", req.Text.Format.Name)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{out}, "usage": map[string]int{"input_tokens": 60, "output_tokens": 30}})
	}))
	defer api.Close()
	buildFixtureWorker(t, source, api.URL, "", fixtureReplacement{"internal/features/botbin/upload.go", `"https://botbin.net/upload"`, fmt.Sprintf("%q", publisher.URL)})
	withLiveAgentEnv(t, []string{"OPENAI_API_KEY=fixture", "BOTBIN_TOKEN=fixture", "BROWSERBASE_API_KEY=", "HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost,::1"}, func(s *session, ask liveMention) {
		if _, err := s.g.DB.Exec("DELETE FROM tool_policy WHERE network=? AND rule=?", s.g.DB.Network, toolspec.HostImage.Name); err != nil {
			t.Fatal(err)
		}
		answer, _ := ask("Tester", "#fixture", "Lolo, check the guest and upload its screenshot to Botbin.")
		if uploads.Load() != 1 || strings.Count(answer, strings.ToLower(viewer)) != 1 || strings.Contains(answer, "ready on the host") {
			t.Fatal(uploads.Load(), answer)
		}
		reviewing.Store(true)
		round.Store(0)
		answer, _ = ask("Tester", "#fixture", "Lolo, check the recorded activity for my previous request.")
		if !strings.Contains(answer, "published and delivered") {
			t.Fatal(answer)
		}
	})
}

// Opt-in smoke test using only a synthetic image in a private fixture channel.
// The provider and Botbin are real. No messages are sent to a public IRC server.
func TestLiveHostImageDelivery(t *testing.T) {
	if os.Getenv("LOLO_LIVE_HOST_IMAGE") != "1" {
		t.Skip("requires a worker binary, provider credentials and a real Botbin upload")
	}
	var imageBytes bytes.Buffer
	if err := png.Encode(&imageBytes, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "sample.png")
	if err := os.WriteFile(path, imageBytes.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	withLiveAgentEnv(t, []string{"BROWSERBASE_API_KEY="}, func(s *session, ask liveMention) {
		if _, err := s.g.DB.Exec("DELETE FROM tool_policy WHERE network=? AND rule=?", s.g.DB.Network, toolspec.HostImage.Name); err != nil {
			t.Fatal(err)
		}
		answer, calls := ask("Tester", "#fixture", "Lolo, upload this host screenshot to Botbin and give me its link: "+path)
		var link string
		if err := s.g.DB.QueryRow("SELECT url FROM artifact_receipts WHERE kind=?", toolspec.HostImage.Name).Scan(&link); err != nil {
			t.Fatal(err, answer, calls)
		}
		if !v1.PasteViewerURL(link) || !strings.Contains(answer, strings.ToLower(link)) {
			t.Fatal(answer, link)
		}
		client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		id := strings.TrimPrefix(link, "https://botbin.net/paste/")
		resp, err := client.Get("https://files.botbin.net/" + id + ".png")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(io.LimitReader(resp.Body, int64(imageBytes.Len()+1)))
		if err != nil || resp.StatusCode != 200 || !bytes.Equal(b, imageBytes.Bytes()) {
			t.Fatal("hosted PNG does not match the fixture", resp.StatusCode)
		}
		t.Log("Botbin returned the original PNG bytes for the viewer link delivered by IRC")
	})
}
