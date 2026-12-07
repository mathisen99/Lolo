package openai

import (
	"context"
	"encoding/json"
	"errors"
	"lolo.local/ai-worker/internal/features/attachment"
	"lolo.local/ai-worker/internal/features/browserbase"
	"lolo.local/ai-worker/internal/features/selfsource"
	"lolo.local/ai-worker/internal/features/websearch"
	"lolo.local/ai-worker/internal/meter"
	"lolo.local/contracts/ircformat"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

type pageDraftKey struct{}
type pageDraft struct {
	strings.Builder
}

func (g *Generator) runFunction(ctx context.Context, q v1.Request, c call, round int, budget int64, selected *v1.Usage, evidence mathEvidence) (out outcome) {
	out = outcome{result: v1.ToolResult{Status: "invalid_arguments"}}
	spec, ok := toolspec.Find(c.name)
	if !ok || !q.ToolAccess.Has(c.name, "") {
		out.result.Status = "not_permitted"
		return out
	}
	started := false
	if q.ChannelContext && !spec.Gateway && g.tools != nil {
		defer func() {
			if !started && out.result.Status != "" && out.result.Status != "ok" {
				var ack v1.ToolResult
				_ = g.tools.Post(ctx, "/v1/tools", v1.ToolCall{RequestID: q.ID, Name: c.name, Phase: "preflight", CallID: c.id, Round: round, Status: out.result.Status}, &ack)
			}
		}()
	}
	spec = effectiveDefinition(spec, *q.ToolAccess, q)
	var args map[string]*string
	if json.Unmarshal(c.args, &args) != nil || args == nil {
		return out
	}
	// Presentation metadata travels outside the tool's strict argument schema.
	var subject string
	if phrase, ok := args["progress_subject"]; ok {
		if phrase != nil && len(*phrase) <= 160 {
			subject = strings.TrimSpace(*phrase)
		}
		delete(args, "progress_subject")
		c.args, _ = json.Marshal(args)
	}
	if c.name == toolspec.Page.Name && len(args) == 2 && args["mode"] != nil && args["url"] != nil {
		args["find"] = new(string)
		args["cursor"] = new(string)
	}
	if c.name == toolspec.Page.Name && q.ToolAccess.Has(c.name, "rendered") {
		if _, present := args["target"]; !present {
			args["target"] = new(string)
		}
	}
	if _, supported := spec.Fields["target_nick"]; supported {
		if _, supplied := args["target_nick"]; !supplied {
			args["target_nick"] = new(string)
		}
	}
	if len(args) != len(spec.Fields) {
		return out
	}
	for k := range spec.Fields {
		if args[k] == nil || (!spec.Gateway && !slices.Contains(spec.AllowEmpty, k) && strings.TrimSpace(*args[k]) == "") {
			return out
		}
	}
	if g.run != nil && g.run.plan.ReviewPrevious {
		action := ""
		if args["action"] != nil {
			action = *args["action"]
		}
		original, _ := toolspec.Find(c.name)
		if !original.AllowsInspection(action) {
			out.result.Status = "inspection_only"
			return out
		}
	}
	meta := v1.ToolCall{RequestID: q.ID, Name: c.name, CallID: c.id, Round: round, RoundUsage: selected, ProgressSubject: subject}
	if g.run != nil {
		meta.Agent = g.run.id
	}
	if spec.Gateway {
		if spec.Name == toolspec.HostBash.Name && !q.HostActions && !q.HostShell {
			// Older gateways take this same Bash source under the diagnostics action.
			c.args, _ = json.Marshal(map[string]string{"action": "diagnostics", "input": *args["command"]})
		}
		return g.gatewayCall(ctx, q, spec, meta, c.args)
	}
	if c.name == toolspec.Botbin.Name || c.name == toolspec.PublishPage.Name {
		content := args["content"]
		if c.name == toolspec.PublishPage.Name {
			content = args["html"]
		}
		verification := *args["verification"]
		if verification != "none" && !evidence.supports(*content, strings.Split(verification, "\n")) {
			out.result.Status = "verification_required"
			out.result.Data = "For results attributed to Python, provide the matching recorded phrases in the document and verification field."
			return out
		}
	}
	document := ""
	if c.name == toolspec.PublishPage.Name {
		document = *args["html"]
		if q.BrowserPages {
			draft, _ := ctx.Value(pageDraftKey{}).(*pageDraft)
			if draft == nil {
				return out
			}
			switch *args["stage"] {
			case "append":
				if document == "" {
					return out
				}
				draft.WriteString(document)
				return outcome{result: v1.ToolResult{Status: "ok", Data: map[string]int{"draft_bytes": draft.Len()}}}
			case "publish":
				document = draft.String() + document
			case "replace":
			default:
				return out
			}
			meta.BrowserPage = true
		}
	}
	authorized := false
	var authorization v1.ToolResult
	authorize := func(op, detail string) error {
		if !q.ToolAccess.Has(c.name, op) {
			return errors.New("not_permitted")
		}
		started = true
		meta.Phase = "authorize"
		meta.Operation = op
		if g.run != nil && g.run.plan.ReviewPrevious && args["action"] != nil {
			meta.InspectionAction = *args["action"]
		}
		meta.Detail = logDetail(detail)
		var r v1.ToolResult
		if g.tools.Post(ctx, "/v1/tools", meta, &r) != nil {
			return errors.New("gateway_unavailable")
		}
		if r.Status != "ok" {
			return errors.New(r.Status)
		}
		if !authorized {
			finish, err := meter.Begin(ctx, "function."+c.name)
			if err != nil {
				return err
			}
			finish(v1.MeterEvent{Status: "measured", Units: 1})
		}
		authorization = r
		authorized = true
		return nil
	}
	work := ctx
	stop := func() {}
	if deadline, ok := ctx.Deadline(); ok {
		work, stop = context.WithDeadline(ctx, deadline.Add(-12*time.Second))
	}
	defer stop()
	var err error
	switch c.name {
	case toolspec.Source.Name:
		if err = authorize("", ""); err == nil {
			out.result = selfsource.Inspect(*args["action"], *args["query"], *args["path"], *args["start"])
		}
	case toolspec.Delegate.Name:
		if g.run == nil {
			return outcome{result: v1.ToolResult{Status: "delegation_unavailable"}}
		}
		if err = authorize("", *args["model"]); err == nil {
			out = g.delegate(work, q, c.id, *args["task"], *args["model"], *args["effort"])
		}
	case toolspec.Spending.Name:
		op := "self"
		if *args["subject"] != "self" && !strings.EqualFold(*args["subject"], q.Ask.Speaker) {
			op = "others"
		}
		meta.Arguments = c.args
		if err = authorize(op, ""); err == nil {
			out.result = authorization
		}
	case "search_web":
		query := *args["query"]
		if len(query) > 512 {
			return out
		}
		if err = authorize("", query); err == nil {
			out.result, out.usage, out.detail = websearch.Search(work, g.client, g.model, query, budget)
		}
	case toolspec.RevisePage.Name:
		out, err = g.revisePage(work, args, authorize)
	case toolspec.HostImage.Name:
		out, err = g.publishHostImage(work, q, *args["path"], meta, c.args, authorize)
	case toolspec.Files.Name:
		out, err = g.workFile(work, q, args, authorize)
	case toolspec.Transcript.Name:
		out, err = g.readTranscript(work, q, args, authorize)
	case "read_page":
		mode := *args["mode"]
		if mode == "metadata" || mode == "raw" {
			out, err = g.directPage(work, q, args, authorize)
			break
		}
		if mode != "fetch" && mode != "render" {
			if *args["cursor"] != "" || *args["find"] != "" || args["target"] == nil {
				return out
			}
			out, err = g.useBrowserTab(work, *args["url"], mode, *args["target"], authorize)
			break
		}
		if *args["url"] == "" || (args["target"] != nil && *args["target"] != "") {
			return out
		}
		page, e := browserbase.Window(work, g.browser, *args["url"], mode, *args["find"], *args["cursor"], authorize)
		err = e
		if err == nil {
			out.result = v1.ToolResult{Status: "ok", Count: 1, Data: page}
			out.detail = page.URL
			out.result.ResourceURLs = attachment.Links(page.Text)
		}
	case toolspec.YouTubeSearch.Name, toolspec.YouTubeLookup.Name, toolspec.YouTubeComments.Name:
		out, err = g.readYouTube(work, c.name, args, authorize)
	case toolspec.Python.Name:
		out, err = g.runPython(work, q, *args["code"], *args["mode"], authorize)
	case toolspec.Attachment.Name:
		out, err = g.readAttachment(work, q, *args["url"], *args["question"], budget, authorize)
	case toolspec.Song.Name:
		out, err = g.createSong(work, q, args, authorize)
	case toolspec.Scrimshaw.Name:
		out, err = g.createScrimshaw(work, q, *args["score"], authorize)
	case toolspec.Image.Name:
		out, err = g.makeImage(work, q, args, authorize)
	case toolspec.PublishPage.Name:
		if err = authorize("", ""); err == nil {
			tier, _ := authorization.Data.(string)
			var link string
			link, err = g.pages.Publish(work, document, tier)
			if err == nil {
				out.result = v1.ToolResult{Status: "ok", Count: 1, Data: link}
				out.detail = link
			}
		}
	case toolspec.Botbin.Name:
		content := *args["content"]
		if len(content) > 96<<10 {
			return out
		}
		op := *args["purpose"]
		if op != "requested" && op != "overflow" && op != "companion" {
			return out
		}
		if op == "overflow" {
			limit := q.ReplyBytes
			if limit <= 0 {
				return out
			}
			sample := content[:min(len(content), 2048)]
			for !utf8.ValidString(sample) {
				sample = sample[:len(sample)-1]
			}
			if len(ircformat.Lines(q.ReplyNick(), sample, limit)) > 0 {
				out.result.Status = "fits_channel"
				return out
			}
			meta.OverflowSample = sample
		}
		if err = authorize(op, ""); err == nil {
			link, e := g.paste.Publish(work, q.ID, content)
			if e != nil || !v1.ViewerURL(link) {
				err = errors.New("paste_unavailable")
			} else {
				out.result = v1.ToolResult{Status: "ok", Count: 1, Data: link}
				out.detail = link
			}
		}
	}
	if err != nil {
		out.result.Status = err.Error()
		out.result.Count = 0
	}
	if authorized {
		meta.Phase = "finish"
		meta.OverflowSample = ""
		meta.RoundUsage = nil
		if out.usage.Rounds > 0 {
			meta.RoundUsage = &out.usage
		}
		meta.Status = out.result.Status
		meta.Detail = logDetail(out.detail)
		if c.name == "create_paste" || c.name == toolspec.Image.Name {
			meta.Detail = out.detail
		}
		if !g.confirmToolResult(ctx, meta) && out.result.Status == "ok" {
			out.result = v1.ToolResult{Status: "receipt_unconfirmed", Data: "The tool reported success but the gateway could not confirm the result. Explain the missing confirmation. Repeating the operation can produce duplicates."}
			out.detail = ""
			out.screenshot = ""
		}
	}
	return out
}

// Retry the acknowledgment, using the original call ID. The provider has already run.
func (g *Generator) confirmToolResult(ctx context.Context, meta v1.ToolCall) bool {
	for range 3 {
		attempt, cancel := context.WithTimeout(ctx, 2*time.Second)
		var ack v1.ToolResult
		err := g.tools.Post(attempt, "/v1/tools", meta, &ack)
		cancel()
		if err == nil && ack.Status == "ok" {
			return true
		}
		if ctx.Err() != nil || (err == nil && ack.Status != "storage_unavailable" && ack.Status != "quota_unavailable") {
			break
		}
	}
	return false
}

// Strip credential-bearing query strings and fragments from the local activity stream.
func logDetail(s string) string {
	fields := strings.Fields(s)
	for i, word := range fields {
		u, e := url.Parse(word)
		if e == nil && u.Host != "" {
			u.User = nil
			u.RawQuery = ""
			u.Fragment = ""
			fields[i] = u.String()
		}
	}
	runes := []rune(strings.Join(fields, " "))
	return string(runes[:min(800, len(runes))])
}
