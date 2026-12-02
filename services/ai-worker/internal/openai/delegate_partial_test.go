package openai

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"lolo.local/ai-worker/internal/features/websearch"
	"lolo.local/ai-worker/internal/meter"
	"lolo.local/contracts/modelpolicy"
	"lolo.local/contracts/toolspec"
	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
)

func TestIncompleteResearchReturnsObservedSource(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "gate")
	l, err := net.Listen("unix", gate)
	if err != nil {
		t.Fatal(err)
	}
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(v1.ToolResult{Status: "ok"}) })}
	go server.Serve(l)
	defer server.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Tools []struct{ Name, Type string }
			Input json.RawMessage
		}
		json.NewDecoder(r.Body).Decode(&p)
		w.Header().Set("Content-Type", "application/json")
		if len(p.Tools) == 1 && p.Tools[0].Type == "web_search" {
			w.Write([]byte(`{"status":"completed","output":[{"type":"web_search_call","action":{"type":"search","sources":[{"type":"url","url":"https://example.org/costs"}]}},{"type":"message","content":[{"type":"output_text","text":"Reported annual cost was 240 units."}]}],"usage":{"output_tokens":10}}`))
			return
		}
		if strings.Contains(string(p.Input), "Reported annual cost") {
			w.Write([]byte(`{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"usage":{"output_tokens":20}}`))
			return
		}
		w.Write([]byte(`{"status":"completed","output":[{"type":"function_call","name":"search_web","call_id":"lookup","arguments":"{\"query\":\"annual cost\"}"}],"usage":{"output_tokens":10}}`))
	}))
	defer api.Close()
	b := meter.NewBudget(8192, 8, 4)
	plan := modelpolicy.Plan{Main: modelpolicy.Default(), Limits: modelpolicy.OrdinaryLimits()}
	g := Generator{model: plan.Main.Model, client: sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(api.URL+"/")), tools: unixhttp.New(gate), run: &agentExecution{id: "main", plan: plan, budget: b}}
	access := toolspec.Grants{toolspec.Search.Name: {}}
	child := b.Branches(1)[0]
	defer b.Reclaim(child)
	ctx := context.WithValue(context.Background(), branchKey{}, child)
	out := g.delegate(ctx, v1.Request{ID: "question", Channel: "#fixture", ToolAccess: &access}, "agent", "Look up the annual cost.", "", "low")
	raw, _ := json.Marshal(out.result.Data)
	if out.result.Status != "output_limit" || !strings.Contains(string(raw), "240 units") || !strings.Contains(string(raw), "https://example.org/costs") || len(out.math) != 0 {
		t.Fatal(out.result.Status, string(raw))
	}
}

func TestDelegatedSearchKeepsExactEvidenceAndLabelsLeads(t *testing.T) {
	reply := "https://example.org/discussions/" + strings.Repeat("word", 90) + "#reply-7"
	const lead = "https://example.org/index"
	f := websearch.Findings{Text: "Two reports disagree.", Citations: []websearch.Source{{URL: reply}},
		Candidates: []websearch.Source{{URL: lead}}, Incomplete: true}
	agent := agentExecution{}
	agent.observe(call{name: toolspec.Search.Name}, outcome{result: v1.ToolResult{Status: "ok", Data: f}})
	o := agent.observations[0]
	if !o.Partial || len(o.Sources) != 1 || o.Sources[0] != reply || len(o.Candidates) != 1 || o.Candidates[0] != lead {
		t.Fatal(o)
	}
}

func TestDeniedSearchReturnsExtraBudgetWithoutSubmission(t *testing.T) {
	limits := modelpolicy.OrdinaryLimits()
	b := meter.NewBudget(int64(limits.Output), 5, limits.Rounds)
	g := Generator{run: &agentExecution{budget: b, plan: modelpolicy.Plan{Limits: limits}}}
	access := toolspec.Grants{}
	calls := []call{{id: "one", name: toolspec.Search.Name, args: json.RawMessage(`{"query":"a public question"}`)}}
	used := 0
	results := g.batch(context.Background(), v1.Request{ToolAccess: &access}, calls, 1, int64(limits.Output), &used, map[string]bool{}, nil, nil)
	if _, left, _ := b.Available(); left != 4 || results[0].result.Status != "not_permitted" {
		t.Fatal(left, results[0].result)
	}
}
