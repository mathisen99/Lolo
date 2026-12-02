package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"

	"lolo.local/ai-worker/internal/features/artifacts"
	"lolo.local/ai-worker/internal/features/attachment"
	"lolo.local/ai-worker/internal/features/browserbase"
	"lolo.local/ai-worker/internal/features/publicweb"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
)

type browserTabKey struct{}

// Calls that share the live viewport must execute in their original order.
func isTabAction(c call) bool {
	if c.name != toolspec.Page.Name {
		return false
	}
	var args struct{ Mode string }
	return json.Unmarshal(c.args, &args) == nil && args.Mode != "fetch" && args.Mode != "render" && args.Mode != "raw" && args.Mode != "metadata"
}

func (g *Generator) directPage(ctx context.Context, q v1.Request, a map[string]*string, auth browserbase.Authorize) (outcome, error) {
	raw, mode := *a["url"], *a["mode"]
	if *a["find"] != "" || a["target"] != nil && *a["target"] != "" {
		return outcome{}, errors.New("invalid_arguments")
	}
	if !g.canReadSource(ctx, q, raw) {
		return outcome{}, errors.New("source_url_not_observed")
	}
	if err := auth("basic", mode+" "+raw); err != nil {
		return outcome{}, err
	}
	inspect := g.inspectSource
	if inspect == nil {
		inspect = publicweb.Inspect
	}
	data, err := inspect(ctx, raw, mode == "metadata", *a["cursor"])
	if err != nil {
		return outcome{}, err
	}
	text := data.Text
	if data.Partial {
		// A byte range can end halfway through a URL. Admit only complete tokens.
		if i := strings.LastIndexAny(text, " \t\r\n<>\"\x60"); i >= 0 {
			text = text[:i]
		} else {
			text = ""
		}
	}
	return outcome{result: v1.ToolResult{Status: "ok", Count: 1, Data: data, SourceURLs: []string{raw}, ResourceURLs: attachment.Links(text)}, detail: mode + " " + raw}, nil
}

func (g *Generator) useBrowserTab(ctx context.Context, url, mode, target string, auth browserbase.Authorize) (outcome, error) {
	b, ok := g.browser.(interface {
		UseTab(context.Context, *browserbase.Tab, string, string, string, browserbase.Authorize) (browserbase.TabView, []byte, error)
	})
	tab, _ := ctx.Value(browserTabKey{}).(*browserbase.Tab)
	files, _ := ctx.Value(filesKey{}).(*artifacts.Set)
	if !ok || tab == nil || files == nil {
		return outcome{}, errors.New("browser_tab_unavailable")
	}
	view, data, err := b.UseTab(ctx, tab, url, mode, target, func(op, source string) error { return auth(op, mode+" "+source) })
	if err != nil {
		return outcome{}, err
	}
	out := outcome{result: v1.ToolResult{Status: "ok", Count: 1, Data: view, SourceURLs: []string{view.URL}}, detail: mode + " " + view.URL}
	if mode == "screenshot" || mode == "pdf" {
		name := "page.pdf"
		if mode == "screenshot" {
			name = "page.png"
		}
		f, err := artifacts.Output(name, data)
		if err != nil {
			return outcome{}, err
		}
		handle, err := files.Put(f)
		if err != nil {
			return outcome{}, err
		}
		receipt := map[string]any{"url": view.URL, "title": view.Title, "handle": handle, "name": name, "type": f.MIME, "bytes": len(data)}
		if len(view.OmittedHosts) > 0 {
			receipt["omitted_asset_hosts"] = view.OmittedHosts
		}
		out.result.Data = receipt
		if mode == "screenshot" && len(data) <= 1<<20 {
			out.screenshot = "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
		}
	}
	return out, nil
}
