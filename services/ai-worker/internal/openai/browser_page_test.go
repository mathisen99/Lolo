package openai

import (
	"context"
	"encoding/json"
	"lolo.local/contracts/toolspec"
	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
	"net"
	"net/http"
	"path/filepath"

	"testing"
)

func TestDraftChunksAndFinalPublish(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gate")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	phases := make(chan string, 3)
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c v1.ToolCall
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil || !c.BrowserPage {
			t.Error("missing page negotiation")
		}
		phases <- c.Phase
		_ = json.NewEncoder(w).Encode(v1.ToolResult{Status: "ok", Data: "browser"})
	})}
	go server.Serve(ln)
	defer server.Close()
	page := new(testPage)
	g := Generator{tools: unixhttp.New(path), pages: page}
	grants := toolspec.Policy{}.Grants("admin")
	q := v1.Request{ID: "request", BrowserPages: true, ToolAccess: &grants}
	ctx := context.WithValue(t.Context(), pageDraftKey{}, new(pageDraft))
	for i, stage := range []string{"append", "append", "publish"} {
		args, _ := json.Marshal(map[string]string{"stage": stage, "html": []string{"<main>", "Hi", "</main>"}[i], "verification": "none"})
		got := g.runFunction(ctx, q, call{name: "publish_page", id: stage, args: args}, 1, 0, nil, nil)
		if got.result.Status != "ok" {
			t.Fatal(got)
		}
		if i < 2 && (got.detail != "" || len(phases) != 0) {
			t.Fatal("draft triggered external publication")
		}
	}
	if page.html != "<main>Hi</main>" || page.tier != "browser" || len(phases) != 2 {
		t.Fatal(page, len(phases))
	}
}
