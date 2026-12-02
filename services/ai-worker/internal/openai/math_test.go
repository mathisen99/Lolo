package openai

import (
	"context"
	"encoding/json"
	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"lolo.local/contracts/toolspec"
	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestClaimOfPythonVerificationNeedsReceipts(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Choice json.RawMessage `json:"tool_choice"`
		}
		json.NewDecoder(r.Body).Decode(&p)
		calls++
		if calls == 2 && len(p.Choice) > 0 {
			t.Error("verification feedback must allow the model to select its own tool")
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": `{"answer":"unchecked guess","summary":"guess","python_verified":true}`}}}}})
	}))
	defer srv.Close()
	g := Generator{client: sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(srv.URL+"/")), model: "gpt-6.2-sol"}
	grants := toolspec.Policy{}.Grants("normal")
	reply := g.Generate(context.Background(), v1.Request{ToolAccess: &grants, Ask: v1.Line{Text: "och vad blir hälften?"}})
	if calls < 2 || reply.Answer != "" || reply.Failure != "math_unverified" {
		t.Fatal(calls, reply)
	}
}

func TestMathPublicationRequiresEarlierReceipt(t *testing.T) {
	grants := toolspec.Policy{}.Grants("admin")
	q := v1.Request{ToolAccess: &grants}
	g := Generator{}
	c := call{name: toolspec.Botbin.Name, id: "paste", args: json.RawMessage(`{"content":"The result is 12","purpose":"requested","verification":"math"}`)}
	if got := g.runFunction(context.Background(), q, c, 1, 0, nil, nil); got.result.Status != "verification_required" {
		t.Fatal(got)
	}
	c = call{name: toolspec.PublishPage.Name, id: "page", args: json.RawMessage(`{"html":"<p>The result is 12</p>","verification":"math"}`)}
	if got := g.runFunction(context.Background(), q, c, 1, 0, nil, nil); got.result.Status != "verification_required" {
		t.Fatal(got)
	}

}

func TestMathEvidenceMustMatchDraft(t *testing.T) {
	evidence := make(mathEvidence)
	evidence.record("ready\nRESULT: 2 + 2 = 4\nRESULT: 9%\n")
	for _, tc := range []struct {
		text, claim string
		want        bool
	}{
		{"Two plus two is five. ready", "ready", false},
		{"2 + 2 = 5", "2 + 2 = 4", false},
		{"2 + 2 = 5", "2 + 2 = 5", false},
		{"The rate is 19%.", "9%", false},
		{"The rate is 9%.", "9%", true},
		{"Result is **2 + 2 = 4**.", "2 + 2 = 4", true},
	} {
		if got := evidence.supports(tc.text, []string{tc.claim}); got != tc.want {
			t.Fatalf("%q with %q returned %v", tc.text, tc.claim, got)
		}
	}
}

func TestAgentUsesMatchingPythonResult(t *testing.T) {
	venv := os.Getenv("LOLO_TEST_VENV")
	if venv == "" {
		t.Skip("set LOLO_TEST_VENV to exercise the installed Python sandbox")
	}
	socket := filepath.Join(t.TempDir(), "gate")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	gateway := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(v1.ToolResult{Status: "ok"})
	})}
	go gateway.Serve(listener)
	defer gateway.Close()
	for _, tc := range []struct{ name, code, claim, want string }{
		{"unrelated Python", "print('ready')", "2 + 2 = 5", "math_unverified"},
		{"different result", "print(f'RESULT: 2 + 2 = {2+2}')", "2 + 2 = 5", "math_unverified"},
		{"matching result", "print(f'RESULT: 2 + 2 = {2+2}')", "2 + 2 = 4", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var rounds atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var output map[string]any
				if rounds.Add(1) == 1 {
					args, _ := json.Marshal(map[string]string{"mode": "offline", "code": tc.code})
					output = map[string]any{"type": "function_call", "call_id": "calculate", "name": "run_python", "arguments": string(args)}
				} else {
					var p struct{ Input json.RawMessage }
					json.NewDecoder(req.Body).Decode(&p)
					if !strings.Contains(string(p.Input), "exit_code") {
						t.Error("Python output did not reach the model")
					}
					draft, _ := json.Marshal(map[string]any{"answer": tc.claim, "summary": tc.claim, "math": true, "math_evidence": []string{tc.claim}})
					output = map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": string(draft)}}}
				}
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{output}})
			}))
			defer srv.Close()
			g := Generator{client: sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(srv.URL+"/")), model: "gpt-6.2-sol", tools: unixhttp.New(socket), venv: venv}
			grants := toolspec.Grants{toolspec.Python.Name: {"offline"}}
			reply := g.Generate(t.Context(), v1.Request{ID: "math", Ask: v1.Line{Text: "What is two plus two?"}, ToolAccess: &grants})
			if reply.Failure != tc.want || (tc.want == "" && reply.Answer != tc.claim) || (tc.want != "" && reply.Answer != "") {
				t.Fatal(reply, rounds.Load())
			}
		})
	}
}

func TestProofWithoutTools(t *testing.T) {
	const proof = "Two even integers are 2a and 2b. Their sum is 2(a+b), so it is even."
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		body, _ := json.Marshal(map[string]any{"answer": proof, "summary": proof, "python_verified": false, "math_evidence": []string{}})
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": string(body)}}}}})
	}))
	defer srv.Close()
	g := Generator{client: sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(srv.URL+"/")), model: "fixture"}
	grants := toolspec.Policy{}.Grants("normal")
	r := g.Generate(t.Context(), v1.Request{ToolAccess: &grants, Ask: v1.Line{Text: "Prove the sum of two even integers is even, without tools."}})
	if calls != 1 || r.Failure != "" || r.Answer != proof {
		t.Fatal(calls, r)
	}
}
