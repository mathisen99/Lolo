package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"lolo.local/ai-worker/internal/meter"
	"lolo.local/contracts/modelpolicy"
	"lolo.local/contracts/toolspec"
	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
)

func TestOwnerContinuesSavedDraftAfterOutputLimit(t *testing.T) {
	profile := modelpolicy.Default()
	limits := modelpolicy.QuestionLimits(true, modelpolicy.Limits{Output: modelpolicy.OwnerMaxOutput})
	budget := meter.NewBudget(int64(limits.Output), limits.Tools, limits.Rounds)
	ctx := meter.ForAgent(context.Background(), "main", profile, budget)
	stages := 0
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Max   int `json:"max_output_tokens"`
			Input json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Error(err)
			return
		}
		stages++
		w.Header().Set("Content-Type", "application/json")
		status := "completed"
		var output any
		tokens := 100
		makeCall := func(stage, html string) any {
			args, _ := json.Marshal(map[string]string{"stage": stage, "html": html, "verification": "none"})
			return map[string]any{"type": "function_call", "call_id": fmt.Sprintf("page%d", stages), "name": "publish_page", "arguments": string(args)}
		}
		switch stages {
		case 1:
			if p.Max != modelpolicy.DefaultOutput {
				t.Errorf("owner per-call allowance: %d", p.Max)
			}
			output = makeCall("append", "<main>")
		case 2:
			status = "incomplete"
			tokens = p.Max
			output = makeCall("publish", "DISCARDED")
		case 3:
			input := string(p.Input)
			if p.Max <= modelpolicy.DefaultOutput || strings.Contains(input, "DISCARDED") || !strings.Contains(input, "incomplete output was discarded") || !strings.Contains(input, "draft_bytes") {
				t.Errorf("invalid recovery: cap=%d", p.Max)
			}
			output = makeCall("publish", "<img src='crystal.svg'></main>")
		case 4:
			output = map[string]any{"type": "message", "content": []any{map[string]any{"type": "output_text", "text": `{"answer":"Here is the presentation.","summary":"Presentation","math":false}`}}}
		default:
			t.Errorf("unexpected round %d", stages)
		}
		body := map[string]any{"status": status, "output": []any{output}, "usage": map[string]int{"output_tokens": tokens}}
		if status == "incomplete" {
			body["incomplete_details"] = map[string]string{"reason": "max_output_tokens"}
		}
		json.NewEncoder(w).Encode(body)
	}))
	defer api.Close()
	socket := filepath.Join(t.TempDir(), "gate")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	authorizations := 0
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c v1.ToolCall
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
			t.Error(err)
			return
		}
		if c.Phase == "authorize" {
			authorizations++
		}
		json.NewEncoder(w).Encode(v1.ToolResult{Status: "ok", Data: "browser"})
	})}
	go server.Serve(ln)
	defer server.Close()
	page := new(testPage)
	g := Generator{client: sdk.NewClient(option.WithAPIKey("test"), option.WithBaseURL(api.URL+"/")), model: profile.Model, tools: unixhttp.New(socket), pages: page, run: &agentExecution{id: "main", plan: modelpolicy.Plan{Main: profile, Limits: limits}, budget: budget}}
	access := toolspec.Grants{toolspec.PublishPage.Name: {}}
	q := v1.Request{ID: "owner", Bot: "Lolo", Channel: "#fixture", OwnerBudget: true, BrowserPages: true, ToolAccess: &access, Ask: v1.Line{Speaker: "owner", Text: "Lolo, make an illustrated presentation."}}
	r := g.Generate(ctx, q)
	if r.Failure != "" || r.PasteURL == "" || authorizations != 1 || stages != 4 || page.html != "<main><img src='crystal.svg'></main>" || r.Usage.Output != modelpolicy.DefaultOutput+300 {
		t.Fatal(r, stages, authorizations, page.html)
	}
}

func TestFinalAnswerCanRecoverWithinAuthorizedBudget(t *testing.T) {
	profile := modelpolicy.Default()
	limits := modelpolicy.OrdinaryLimits()
	budget := meter.NewBudget(5000, 0, 0)
	ctx := meter.ForAgent(context.Background(), "main", profile, budget)
	var calls int
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Max    int    `json:"max_output_tokens"`
			Choice string `json:"tool_choice"`
		}
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Error(err)
			return
		}
		calls++
		w.Header().Set("Content-Type", "application/json")
		if p.Choice != "none" {
			t.Error("recovery opened more tool work")
		}
		if calls == 1 {
			if p.Max != 3072 {
				t.Error("initial cap", p.Max)
			}
			fmt.Fprint(w, `{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[],"usage":{"output_tokens":3072}}`)
			return
		}
		if p.Max != 1928 {
			t.Error("retry exceeded remaining grant", p.Max)
		}
		fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"answer\":\"Available evidence.\",\"summary\":\"Evidence\",\"math\":false}"}]}],"usage":{"output_tokens":40}}`)
	}))
	defer api.Close()
	g := Generator{client: sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(api.URL+"/")), model: profile.Model, run: &agentExecution{id: "main", plan: modelpolicy.Plan{Main: profile, Limits: limits}, budget: budget}}
	access := toolspec.Grants{toolspec.Search.Name: {}}
	reply := g.Generate(ctx, v1.Request{ID: "test", Channel: "#fixture", Ask: v1.Line{Speaker: "reader", Text: "What did we find?"}, ToolAccess: &access})
	if calls != 2 || reply.Failure != "" || reply.Answer != "Available evidence." {
		t.Fatal(calls, reply)
	}
}
