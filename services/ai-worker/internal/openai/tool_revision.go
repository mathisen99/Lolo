package openai

import (
	"context"
	"errors"
	"lolo.local/ai-worker/internal/features/botbin"
	"lolo.local/ai-worker/internal/features/browserbase"
	v1 "lolo.local/contracts/v1"
	"strconv"
	"strings"
)

type revisionKey struct{}
type revisionDraft struct {
	original                  botbin.Revision
	source, draft             string
	passed, edited, committed bool
}

func (g *Generator) revisePage(ctx context.Context, a map[string]*string, auth func(string, string) error) (outcome, error) {
	link, op, sel, value := *a["url"], *a["action"], *a["select"], *a["value"]
	bad := errors.New("invalid_revision_arguments")
	d, _ := ctx.Value(revisionKey{}).(*revisionDraft)
	if d == nil || !v1.PageURL(link) {
		return outcome{}, bad
	}
	if e := auth("", link); e != nil {
		return outcome{}, e
	}
	client, ok := g.pages.(interface {
		Revision(context.Context, string, string, string, string, string) (botbin.Revision, error)
	})
	if !ok {
		return outcome{}, errors.New("page_revisions_unavailable")
	}
	if d.committed {
		return outcome{}, errors.New("revision_already_committed")
	}
	if op != "open" && d.original.URL != link {
		return outcome{}, errors.New("open_original_page_first")
	}
	result := func(data any) outcome { return outcome{result: v1.ToolResult{Status: "ok", Count: 1, Data: data}} }
	switch op {
	case "open":
		if value != "" {
			return outcome{}, bad
		}
		if d.original.URL != link {
			r, e := client.Revision(ctx, link, "open", "", "", "")
			if e != nil {
				return outcome{}, e
			}
			*d = revisionDraft{original: r, source: r.Source}
		}
		offset := 0
		if sel != "" {
			n, e := strconv.Atoi(sel)
			if e != nil {
				return outcome{}, bad
			}
			offset = n
		}
		r := []rune(d.source)
		if offset < 0 || offset > len(r) {
			return outcome{}, bad
		}
		end := min(len(r), offset+8000)
		return result(map[string]any{"source": string(r[offset:end]), "end_offset": end, "more": end < len(r), "revision": d.original.Version}), nil
	case "edit":
		src := value
		if sel != "" {
			if strings.Count(d.source, sel) != 1 {
				return outcome{}, errors.New("fragment_missing_or_ambiguous")
			}
			src = strings.Replace(d.source, sel, value, 1)
		}
		if len(src) > 2<<20 || strings.TrimSpace(src) == "" {
			return outcome{}, bad
		}
		d.source = src
		d.draft = ""
		d.passed = false
		d.edited = true
		return result(map[string]int{"draft_bytes": len(src)}), nil
	case "preview":
		b, ok := g.browser.(interface {
			Preview(context.Context, string, string, string, string) (browserbase.Preview, error)
		})
		if !ok {
			return outcome{}, errors.New("preview_unavailable")
		}
		d.passed = false
		if value == "" {
			value = "desktop"
		}
		if value != "desktop" && value != "mobile" {
			return outcome{}, bad
		}
		target := link
		if d.edited {
			if d.draft == "" {
				r, e := client.Revision(ctx, link, "preview", d.original.Version, d.source, "")
				if e != nil {
					return outcome{}, e
				}
				d.draft = r.URL
			}
			target = d.draft
		}
		shot, e := b.Preview(ctx, target, d.source, value, sel)
		if e != nil {
			return outcome{result: v1.ToolResult{Data: shot.Errors}}, e
		}
		d.passed = d.edited && len(shot.Errors) == 0
		out := result(map[string]any{"preview": shot, "can_commit": d.passed, "viewport": value})
		if shot.Screenshot != "" {
			out.screenshot = "data:image/jpeg;base64," + shot.Screenshot
		}
		return out, nil
	case "commit":
		if value != "" || sel != "" || !d.passed || d.draft == "" {
			return outcome{}, errors.New("successful_preview_required")
		}
		r, e := client.Revision(ctx, link, "commit", d.original.Version, "", d.draft)
		if e != nil {
			return outcome{}, e
		}
		d.committed = true
		out := result(map[string]string{"viewer_url": r.URL, "expires_at": r.ExpiresAt})
		out.detail = r.URL
		return out, nil
	}
	return outcome{}, bad
}
