package irc

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/hostops"
)

type pasteTransport func(*http.Request) (*http.Response, error)

func (f pasteTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestHostPasteChannelDelivery(t *testing.T) {
	const network = "https://botbin.net/paste/Abcdef123456"
	const raw = "https://files.botbin.net/Qwerty123456.png"
	const tasks = "https://botbin.net/paste/Qwerty123456"
	const missing = "https://botbin.net/paste/Missing12345"
	const invented = "https://botbin.net/paste/Invent123456"
	out := hostops.Output{Text: fmt.Sprintf("Network: %s\n{\"raw_url\":%q,\"viewer_url\":%q}\n%s\n", network, raw, tasks, missing)}
	lookups := make(map[string]int)
	client := &http.Client{Transport: pasteTransport(func(req *http.Request) (*http.Response, error) {
		id := strings.TrimSuffix(strings.TrimPrefix(req.URL.Path, "/"), "/info")
		if req.URL.String() != "https://botbin.net/"+id+"/info" || req.Method != http.MethodGet {
			t.Fatalf("unexpected metadata request %s %s", req.Method, req.URL)
		}
		lookups[id]++
		status := http.StatusOK
		if id == "Missing12345" {
			status = http.StatusNotFound
		}
		body := fmt.Sprintf(`{"short_id":%q,"expires_at":%q}`, id, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	links := hostPasteLinks(t.Context(), client, "shell", "ok", out)
	if len(lookups) != 3 || lookups["Qwerty123456"] != 1 || !slices.Equal(links, []string{network, raw, tasks}) {
		t.Fatal(lookups, links)
	}

	s := newSession(fixture(t), &wire{outgoing: make(chan string, 16), aiOut: make(chan aiPacket, 4)}, "host-uploads")
	s.ai = newAI(t.Context())
	s.ready = true
	for _, line := range []string{":Lolo!u@host JOIN #room", ":Mira!i@host JOIN #room"} {
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	q := &question{key: "#room", nick: "Mira", mask: "mira!i@host", room: s.info["#room"], ctx: ctx, stop: cancel, started: time.Now(),
		request: v1.Request{ID: "host-img", Channel: "#room", Ask: v1.Line{Speaker: "Mira"}}}
	s.ai.active[q.request.ID] = q
	q.room.history = s.recentHistory(q.key, "", q.started, q.started)
	job := toolJob{lookup: lookup{ctx: ctx, reply: make(chan v1.ToolResult, 1)}, q: q, start: time.Now()}
	s.finishHost(hostCompletion{job: job, result: out, status: "ok", links: links})
	if got := <-job.reply; got.Status != "ok" || !slices.Equal(got.ResourceURLs, links) {
		t.Fatal(got)
	}
	answer := "Network settings: " + network + "\nTask Manager: " + tasks + "\nOther links: " + missing + " " + invented
	s.completeAI(completion{id: q.request.ID, reply: v1.Reply{ID: q.request.ID, Answer: answer}})
	var packets []string
	for len(q.lines) > 0 {
		s.tickAI(time.Now())
		select {
		case p := <-s.w.aiOut:
			if !strings.HasPrefix(p.line, "PRIVMSG #room :") {
				t.Fatal(p.line)
			}
			packets = append(packets, p.line)
			s.writtenAI(p.id)
		default:
			t.Fatal("no channel delivery")
		}
	}
	got := strings.Join(packets, "\n")
	if strings.Count(got, network) != 1 || strings.Count(got, tasks) != 1 || strings.Contains(got, raw) ||
		strings.Contains(got, missing) || strings.Contains(got, invented) || strings.Count(got, "[Lolo could not confirm this Botbin URL]") != 2 {
		t.Fatal(got)
	}
}

func TestHostPasteRequiresCurrentMetadataAndSuccessfulOutput(t *testing.T) {
	const url = "https://botbin.net/paste/Abcdef123456"
	never := &http.Client{Transport: pasteTransport(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected request %s", req.URL)
		return nil, nil
	})}
	for _, tc := range []struct {
		action, status string
		out            hostops.Output
	}{
		{"shell", "command_failed", hostops.Output{Text: url}},
		{"job", "ok", hostops.Output{Text: url, Withheld: true}},
		{"diagnostics", "ok", hostops.Output{Text: url}},
		{"shell", "ok", hostops.Output{Text: url + "/settings " + url + "?token=private https://botbin.net.invalid/paste/Abcdef123456"}},
	} {
		if links := hostPasteLinks(t.Context(), never, tc.action, tc.status, tc.out); len(links) != 0 {
			t.Fatal(links)
		}
	}
	for _, body := range []string{`{"short_id":"Different123","expires_at":"2099-01-01T00:00:00Z"}`, `{"short_id":"Abcdef123456","expires_at":"2000-01-01T00:00:00Z"}`, "<html>Not found</html>"} {
		client := &http.Client{Transport: pasteTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		if links := hostPasteLinks(t.Context(), client, "job", "ok", hostops.Output{Text: url}); len(links) != 0 {
			t.Fatal(links)
		}
	}
}
