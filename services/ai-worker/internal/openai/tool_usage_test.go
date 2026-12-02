package openai

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"testing"

	"lolo.local/contracts/toolspec"
	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
)

func TestUsageFunctionUsesGatewayResult(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "gateway.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	const payload = `{"subject":"self","from":"last_request","through":"today"}`
	gate := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c v1.ToolCall
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
			t.Error(err)
		}
		if c.Name != "get_usage" || c.Operation != "self" || c.RequestID != "req" || string(c.Arguments) != payload {
			t.Errorf("unexpected usage lookup %+v", c)
		}
		json.NewEncoder(w).Encode(v1.ToolResult{Status: "ok", Data: map[string]string{"KnownListUSD": "0.016234"}})
	})}
	go gate.Serve(ln)
	defer gate.Close()
	g := Generator{tools: unixhttp.New(socket)}
	grants := toolspec.Policy{}.Grants("normal")
	q := v1.Request{ID: "req", ToolAccess: &grants, Ask: v1.Line{Speaker: "Mira"}}
	got := g.runFunction(context.Background(), q, call{name: "get_usage", id: "lookup", args: json.RawMessage(payload)}, 1, 0, nil, nil)
	if got.result.Status != "ok" || got.result.Data.(map[string]any)["KnownListUSD"] != "0.016234" {
		t.Fatal(got)
	}
}
