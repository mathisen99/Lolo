package openai

import (
	"context"
	"encoding/json"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lolo.local/ai-worker/internal/features/browserbase"
	"lolo.local/ai-worker/internal/meter"
	"lolo.local/contracts/modelpolicy"
	"lolo.local/contracts/toolspec"
	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
)

// Exercise ordinary conversation routing and provider reads without sending an IRC message.
func TestLiveResearch(t *testing.T) {
	if os.Getenv("LOLO_LIVE_RESEARCH") != "1" {
		t.Skip("opt-in live research replay")
	}
	key, browserKey := os.Getenv("OPENAI_API_KEY"), os.Getenv("BROWSERBASE_API_KEY")
	if key == "" || browserKey == "" {
		t.Fatal("missing research provider credentials")
	}
	profile := modelpolicy.Default()
	access := toolspec.Grants{toolspec.Search.Name: {}, toolspec.Page.Name: {"basic", "rendered"}}
	ownerAccess := maps.Clone(access)
	ownerAccess[toolspec.PublishPage.Name] = nil
	socket := filepath.Join(t.TempDir(), "gateway.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/meter" {
			var event v1.MeterEvent
			if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
				t.Error(err)
				return
			}
			if event.Phase == "finish" && event.Kind == "openai.web_search" {
				t.Logf("%s: search receipt %s, billable requests=%d incomplete=%v", event.RequestID, event.Status, event.Searches, event.Incomplete)
			}
			json.NewEncoder(w).Encode(true)
			return
		}
		var c v1.ToolCall
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
			t.Error(err)
			return
		}
		ack := v1.ToolResult{Status: "ok"}
		switch c.Phase {
		case "model_route":
			var route modelpolicy.Route
			if err := json.Unmarshal(c.Arguments, &route); err != nil {
				t.Error(err)
			}
			owner := c.RequestID == "presentation" || c.RequestID == "access_followup"
			if owner && route.Limits.Output != modelpolicy.OwnerMaxOutput {
				t.Errorf("owner output allowance: %d", route.Limits.Output)
			}
			ack.Data = modelpolicy.Plan{Main: profile, Limits: modelpolicy.QuestionLimits(owner, route.Limits)}
		case "authorize":
			if c.RequestID == "presentation" && c.Name == toolspec.PublishPage.Name && c.BrowserPage {
				ack.Data = "browser"
			} else if !access.Has(c.Name, c.Operation) {
				ack.Status = "not_permitted"
			}
		case "finish":
			t.Logf("%s: %s %s %s", c.RequestID, c.Name, c.Status, c.Detail)
		}
		json.NewEncoder(w).Encode(ack)
	})}
	go server.Serve(listener)
	defer server.Close()
	g := New(key, profile.Model, "", "", browserbase.New(browserKey), nil, nil, nil, nil)
	g.tools = unixhttp.New(socket)
	page := new(testPage)
	g.pages = page
	const permalink = "https://www.reddit.com/r/redditdev/comments/1rebk4v/comment/o7c2f0d/"
	const mathThread = "https://www.reddit.com/r/math/comments/1y8looz/how_to_get_the_latest_news_in_mathematics/"
	for _, tc := range []struct{ name, question string }{
		{"topic", "Lolo, my Steam Deck OLED's stock case takes up most of my small sling bag. What slimmer setup have people actually carried, and what protection do they give up? Got a source?"},
		{"permalink", "Lolo, what happened to the person who wrote this particular reply and how long did it take? " + permalink},
		{"access_followup", "Lolo so you can not read " + mathThread},
		{"thread_comments", "Lolo what sources do the commenters recommend in this thread? " + mathThread},
		{"documentation", "Lolo, what does the Go standard library say errors.Join returns if all of its arguments are nil? Can you link the reference?"},
		{"followup", "Lolo, what colour did I just say my mug was?"},
		{"presentation", "Lolo, take the previous question and make a professional presentation with images using an interactive paste."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Duration(modelpolicy.DefaultSeconds)*time.Second)
			defer cancel()
			q := v1.Request{ID: tc.name, Bot: "Lolo", Channel: "#fixture", ReplyBytes: 380,
				Ask:        v1.Line{Speaker: "Mira", Person: "m", Text: tc.question},
				ToolAccess: &access, Tools: true, ModelDefault: &profile}
			if tc.name == "access_followup" {
				q.OwnerBudget, q.Participation = true, true
				q.Ask.Speaker, q.Ask.AddressedTo = "Morgan", q.Bot
				q.History = []v1.Line{
					{Speaker: "Morgan", Person: "m", AddressedTo: q.Bot, Text: "Lolo try reaching a reddit page"},
					{Speaker: q.Bot, Person: "bot", AddressedTo: "Morgan", Text: "I tried https://www.reddit.com/r/math/. My page reader returned “access denied,” so I couldn’t read it."},
				}
			}
			if tc.name == "followup" {
				q.History = []v1.Line{{Person: "m", Speaker: "Mira", Text: "My mug is lilac."}}
			}
			if tc.name == "presentation" {
				q.OwnerBudget, q.BrowserPages, q.ToolAccess = true, true, &ownerAccess
				q.History = []v1.Line{{Person: "guest", Speaker: "Kai", Text: "Why does bismuth solidify as fractals?"}}
			}
			reply := g.Generate(meter.Bind(ctx, q.ID, true, g.tools), q)
			t.Logf("answer: %s", reply.Answer)
			if reply.Failure != "" || reply.Answer == "" {
				t.Fatalf("worker failed: %s", reply.Failure)
			}
			if tc.name == "permalink" && !strings.Contains(reply.Answer, permalink) {
				t.Fatal("the reply lost the supplied permalink")
			}
			if tc.name == "access_followup" {
				answer := strings.ToLower(reply.Answer)
				if !strings.Contains(answer, mathThread) || !(strings.Contains(answer, "quanta") || strings.Contains(answer, "tao") || strings.Contains(answer, "rule 7") || strings.Contains(answer, "r/mathematics")) {
					t.Fatal("expected the exact source and a detail from its post or comments")
				}
			}
			if tc.name == "thread_comments" {
				answer := strings.ToLower(reply.Answer)
				if !strings.Contains(answer, mathThread) || !(strings.Contains(answer, "quanta") || strings.Contains(answer, "tao")) {
					t.Fatal("expected a source recommendation from the indexed comments and the thread link")
				}
			}
			if tc.name == "presentation" {
				if reply.PasteURL == "" || page.tier != "browser" || page.html == "" {
					t.Fatal("no complete presentation was delivered to the fixture publisher")
				}
				if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "bismuth.html"), []byte(page.html), 0600); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
