package openai

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"lolo.local/ai-worker/internal/meter"
	"lolo.local/contracts/modelpolicy"
	"lolo.local/contracts/toolspec"
	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
)

func TestLastToolRoundCanPublishRequestedPaste(t *testing.T) {
	const result = "https://botbin.net/fixture"
	socket := filepath.Join(t.TempDir(), "gate")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var receipt atomic.Int32
	gateway := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var call v1.ToolCall
		if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
			t.Error(err)
			return
		}
		if call.Name == toolspec.Botbin.Name && call.Phase == "finish" {
			if call.Round != 12 || call.Detail != result {
				t.Error(call)
			}
			receipt.Add(1)
		}
		json.NewEncoder(w).Encode(v1.ToolResult{Status: "ok"})
	})}
	go gateway.Serve(listener)
	defer gateway.Close()

	var calls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var params struct {
			Input      json.RawMessage
			ToolChoice json.RawMessage `json:"tool_choice"`
		}
		if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
			t.Error(err)
			return
		}
		round := calls.Add(1)
		choice := string(params.ToolChoice)
		input := string(params.Input)
		var output map[string]any
		switch {
		case round <= 11:
			if choice == `"none"` || !strings.Contains(input, "reserve at least one tool round") {
				t.Errorf("round %d lacked delivery guidance or tool access", round)
			}
			output = map[string]any{"type": "function_call", "call_id": fmt.Sprintf("lookup-%d", round), "name": "local_time", "arguments": `{"zone":""}`}
		case round == 12:
			if choice == `"none"` || !strings.Contains(input, "This is the last tool round.") {
				t.Error("the last tool round should remain available for publication")
			}
			output = map[string]any{"type": "function_call", "call_id": "publish", "name": "create_paste", "arguments": `{"purpose":"requested","content":"Merged list.","verification":"none"}`}
		default:
			if round != 13 || choice != `"none"` || !strings.Contains(input, result) {
				t.Errorf("reply round %d should contain the confirmed paste and disable tools", round)
			}
			output = map[string]any{"type": "message", "content": []map[string]string{{"type": "output_text", "text": `{"answer":"The merged list is ready.","summary":"The merged list is ready.","math":false,"math_evidence":[],"source_urls":[],"show_sources":false}`}}}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{output}})
	}))
	defer api.Close()
	limits := modelpolicy.OrdinaryLimits()
	g := Generator{
		model:  modelpolicy.Sol,
		client: sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(api.URL+"/")),
		run:    &agentExecution{id: "main", plan: modelpolicy.Plan{Limits: limits}, budget: meter.NewBudget(int64(limits.Output), limits.Tools, limits.Rounds)},
		tools:  unixhttp.New(socket),
		paste:  new(testPaste),
	}
	grants := toolspec.Grants{toolspec.Clock.Name: {}, toolspec.Botbin.Name: {"requested"}}
	reply := g.Generate(t.Context(), v1.Request{ID: "merged-list", ToolAccess: &grants, Ask: v1.Line{Text: "Publish the merged list as a paste."}})
	if reply.Failure != "" || reply.PasteURL != result || calls.Load() != 13 || receipt.Load() != 1 {
		t.Fatal(reply, calls.Load(), receipt.Load())
	}
}
