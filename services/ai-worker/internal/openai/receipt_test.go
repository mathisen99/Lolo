package openai

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"

	"lolo.local/contracts/toolspec"
	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
)

type pasteProbe struct{ calls int }

func (p *pasteProbe) Publish(context.Context, string, string) (string, error) {
	p.calls++
	return "https://botbin.net/fixture", nil
}

func TestPublicationRetriesReceiptOnly(t *testing.T) {
	for _, tc := range []struct {
		name        string
		acknowledge bool
		want        string
	}{{"temporary", true, "ok"}, {"persistent", false, "receipt_unconfirmed"}} {
		t.Run(tc.name, func(t *testing.T) {
			socket := filepath.Join(t.TempDir(), "gate")
			listener, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			var completions, starts atomic.Int32
			server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var c v1.ToolCall
				if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
					t.Error(err)
					return
				}
				ack := v1.ToolResult{Status: "ok"}
				switch c.Phase {
				case "authorize":
					starts.Add(1)
				case "finish":
					if c.CallID != "paste" || c.Detail != "https://botbin.net/fixture" {
						t.Error(c)
					}
					if n := completions.Add(1); n < 2 || !tc.acknowledge {
						ack.Status = "storage_unavailable"
					}
				default:
					t.Error(c)
				}
				json.NewEncoder(w).Encode(ack)
			})}
			go server.Serve(listener)
			defer server.Close()
			provider := new(pasteProbe)
			g := Generator{tools: unixhttp.New(socket), paste: provider}
			grants := toolspec.Grants{toolspec.Botbin.Name: {"requested"}}
			q := v1.Request{ID: "request", ToolAccess: &grants}
			c := call{name: toolspec.Botbin.Name, id: "paste", args: json.RawMessage(`{"purpose":"requested","content":"fixture","verification":"none"}`)}
			out := g.runFunction(t.Context(), q, c, 1, 0, nil, nil)
			if out.result.Status != tc.want || starts.Load() != 1 || provider.calls != 1 ||
				(!tc.acknowledge && (out.detail != "" || completions.Load() != 3)) ||
				(tc.acknowledge && completions.Load() != 2) {
				t.Fatal(out, starts.Load(), provider.calls, completions.Load())
			}
		})
	}
}
