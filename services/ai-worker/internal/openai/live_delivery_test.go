package openai

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"lolo.local/contracts/modelpolicy"
	"lolo.local/contracts/toolspec"
	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
)

// Opt-in provider regression. Python uses the ordinary offline sandbox. The
// only publisher is local testPage, and no IRC connection is opened.
func TestLiveVerifiedDelivery(t *testing.T) {
	if os.Getenv("LOLO_LIVE_DELIVERY") != "1" {
		t.Skip("opt-in provider fixture")
	}
	key := os.Getenv("OPENAI_API_KEY")
	venv := os.Getenv("LOLO_TEST_VENV")
	if key == "" || venv == "" {
		t.Fatal("missing fixture configuration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	socket := filepath.Join(t.TempDir(), "g")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	launches, verified := 0, 0
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c v1.ToolCall
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
			t.Error(err)
			return
		}
		ack := v1.ToolResult{Status: "ok"}
		mu.Lock()
		switch c.Phase {
		case "model_route":
			var route modelpolicy.Route
			if err := json.Unmarshal(c.Arguments, &route); err != nil {
				t.Error(err)
			}
			ack.Data = modelpolicy.Plan{Main: modelpolicy.Default(), Limits: modelpolicy.QuestionLimits(false, route.Limits), ReviewPrevious: c.RequestID == "followup" && route.ReviewPrevious}
		case "model_launch":
			launches++
		case "finish":
			if c.Name == toolspec.Python.Name && c.Status == "ok" {
				verified++
			}
		case "authorize":
			if c.Name == toolspec.PublishPage.Name {
				ack.Data = "standard"
			}
		}
		mu.Unlock()
		json.NewEncoder(w).Encode(ack)
	})}
	go server.Serve(ln)
	defer server.Close()
	profile := modelpolicy.Default()
	page := new(testPage)
	g := Generator{client: sdk.NewClient(option.WithAPIKey(key), option.WithBaseURL("https://api.openai.com/v1/"), option.WithMaxRetries(0)), tools: unixhttp.New(socket), pages: page, venv: venv, model: profile.Model}
	access := toolspec.Grants{toolspec.Delegate.Name: {}, toolspec.Python.Name: {"offline"}, toolspec.PublishPage.Name: {}}
	q := v1.Request{ID: "forecast", Bot: "Lolo", Channel: "#fixture", ReplyBytes: 350, Ask: v1.Line{Speaker: "Mira", Person: "m", Text: "Lolo, use two subagents to do the math on that comparison, then make an interactive paste for years 5 and 10."}, ToolAccess: &access, Tools: true, History: []v1.Line{{Speaker: "Kai", Text: "Suppose option A costs $1,000 annually, rising 4% each year."}, {Speaker: "Mira", Person: "m", Text: "Compare that against B, a $2,000 upfront payment and $600 each year. Compare cumulative cost, starting from year one."}}}
	execute := func(q v1.Request) v1.Reply {
		q.ModelDefault = &profile
		return g.Generate(ctx, q)
	}
	r := execute(q)
	mu.Lock()
	n, checks := launches, verified
	mu.Unlock()
	if n != 2 || checks == 0 || r.Failure != "" || r.PasteURL != "https://botbin.net/site/aB0012cD3456" || !strings.Contains(page.html, "<script") || !(strings.Contains(page.html, "<input") || strings.Contains(page.html, "<button") || strings.Contains(page.html, "<select")) {
		t.Fatalf("forecast: children=%d verified=%d bytes=%d failure=%s page=%q answer=%q", n, checks, len(page.html), r.Failure, r.PasteURL, r.Answer)
	}
	t.Logf("forecast completed with %d agents, %d successful Python calls, %d HTML bytes and a local publication receipt", n, checks, len(page.html))
	q.ID = "followup"
	q.Ask.Text = "Lolo huh?"
	q.History = append(q.History, v1.Line{Speaker: "Mira", Person: "m", Text: "Lolo, make a forecast of cumulative costs."}, v1.Line{Speaker: "Lolo", Person: "bot", AddressedTo: "Mira", Text: "No verified calculation was available."})
	q.Facts.PreviousFailure = &v1.Attempt{Outcome: "math_unverified", Steps: []v1.StepResult{{Tool: "delegate finished", Outcome: "incomplete_answer", Count: 2}}}
	p := g.Progress(ctx, v1.ProgressRequest{Bot: "Lolo", Speaker: "Mira", Question: "huh?", Context: []v1.ProgressLine{{Speaker: "Lolo", To: "Mira", Text: "No verified calculation was available."}}, PreviousFailure: q.Facts.PreviousFailure})
	if p.Failure != "" || p.Text != "" {
		t.Fatal(p.Failure, p.Text)
	}
	t.Log("Clarification stayed quiet.")
	r = execute(q)
	mu.Lock()
	after, afterChecks := launches, verified
	mu.Unlock()
	if r.Failure != "" || r.Answer == "" || after != n || afterChecks != checks {
		t.Fatalf("clarification restarted work: launches=%d failure=%s answer=%q", after, r.Failure, r.Answer)
	}
	t.Log("clarification:", r.Answer)
	q.ID = "comparison"
	q.Ask = v1.Line{Speaker: "Kai", Person: "k", Text: "Lolo, comment. Do the numbers."}
	q.Facts = v1.Facts{}
	q.History = []v1.Line{{Speaker: "Mira", Text: "The earlier topic was job losses."}, {Speaker: "Kai", Person: "k", Text: "Back to the two firms. If A burns $120 million per year on $600 million sales and B burns $90 million on $300 million sales, is A really the more exposed one relative to sales?"}}
	r = execute(q)
	if r.Failure != "" || !strings.Contains(r.Answer, "20") || !strings.Contains(r.Answer, "30") {
		t.Fatalf("missing calculated comparison in channel reply %q (%s)", r.Answer, r.Failure)
	}
	t.Log("comparison:", r.Answer)
}

func TestLiveProgressDecisions(t *testing.T) {
	if os.Getenv("LOLO_LIVE_DELIVERY") != "1" {
		t.Skip("opt-in provider fixture")
	}
	g := New(os.Getenv("OPENAI_API_KEY"), modelpolicy.Sol, "", "", nil, nil, nil, nil, nil)
	for _, tc := range []struct {
		name    string
		request v1.ProgressRequest
		terms   []string
	}{
		{"ongoing source search", v1.ProgressRequest{Question: "tell me more about the current unlock of nvidia drivers on linux", WaitSeconds: 45, ActiveTool: &v1.ProgressTool{Name: toolspec.Search.Name, Subject: "nvidia drivers"}}, []string{"nvidia", "driver"}},
		{"page read", v1.ProgressRequest{Question: "When is the next release?", WaitSeconds: 45, ActiveTool: &v1.ProgressTool{Name: toolspec.Page.Name, Operation: "basic", Subject: "next release", Site: "example.org"}}, []string{"example.org"}},
		{"ambiguous chat", v1.ProgressRequest{Question: "has anyone heard from Dana?", WaitSeconds: 27}, nil},
		{"image creation", v1.ProgressRequest{Question: "Create an illustration of a harbor at dusk", WaitSeconds: 45, ActiveTool: &v1.ProgressTool{Name: toolspec.Image.Name, Operation: "create", Subject: "harbor at dusk"}}, []string{"harbor", "harbour", "dusk"}},
		{"answer without tools", v1.ProgressRequest{Question: "write a sonnet about the night ferry", WaitSeconds: 45, Answering: true}, []string{"sonnet", "ferry"}},
		{"queued work", v1.ProgressRequest{Question: "Build an interactive page comparing the forecasts", WaitSeconds: 45, Queued: true}, []string{"queue", "wait", "turn"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			tc.request.Bot, tc.request.Speaker = "Lolo", "ExampleRelay"
			r := g.Progress(ctx, tc.request)
			if r.Failure != "" || (r.Text != "") != (len(tc.terms) > 0) {
				t.Fatal(r.Failure, r.Text)
			}
			text := strings.ToLower(r.Text)
			if len(tc.terms) > 0 && !slices.ContainsFunc(tc.terms, func(word string) bool { return strings.Contains(text, word) }) {
				t.Fatalf("expected an English status about the supplied task or queue: %q", r.Text)
			}
			t.Logf("update = %q", r.Text)
		})
	}
}
