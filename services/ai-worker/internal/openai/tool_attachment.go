package openai

import (
	"context"
	"errors"
	"lolo.local/ai-worker/internal/features/artifacts"
	"lolo.local/ai-worker/internal/features/attachment"
	"lolo.local/ai-worker/internal/features/publicweb"
	v1 "lolo.local/contracts/v1"
	"slices"
)

func (g *Generator) fetch(ctx context.Context, raw string, limit int64) (publicweb.File, error) {
	if g.fetchFile != nil {
		return g.fetchFile(ctx, raw, limit)
	}
	return publicweb.Fetch(ctx, raw, limit)
}

func requestFile(ctx context.Context, handle string) (artifacts.File, bool) {
	if files, _ := ctx.Value(filesKey{}).(*artifacts.Set); files != nil {
		return files.Get(handle)
	}
	return artifacts.File{}, false
}

func (g *Generator) canReadSource(ctx context.Context, q v1.Request, ref string) bool {
	if _, ok := requestFile(ctx, ref); ok {
		return true
	}
	return attachment.Shared(q, ref) && (g.run == nil || g.run.depth == 0 || g.run.attachments[ref] || slices.Contains(q.ResourceURLs, ref))
}

func (g *Generator) readDocument(ctx context.Context, raw string) (attachment.Document, error) {
	if file, ok := requestFile(ctx, raw); ok {
		return attachment.Identify(publicweb.File{Bytes: file.Data, Type: file.MIME, Path: file.Name})
	}
	f, err := g.fetch(ctx, raw, attachment.MaxBytes)
	if err != nil {
		return attachment.Document{}, err
	}
	return attachment.Identify(f)
}
func (g *Generator) readAttachment(ctx context.Context, q v1.Request, raw, question string, budget int64, authorize func(string, string) error) (outcome, error) {
	if !g.canReadSource(ctx, q, raw) || len(question) > 1600 {
		return outcome{}, errors.New("use_shared_attachment_url")
	}
	if err := authorize("", raw); err != nil {
		return outcome{}, err
	}
	doc, err := g.readDocument(ctx, raw)
	if err != nil {
		return outcome{}, err
	}
	answer, usage, err := attachment.Inspect(ctx, g.client, g.model, question, doc, budget)
	if err != nil {
		return outcome{usage: usage}, err
	}
	return outcome{result: v1.ToolResult{Status: "ok", Count: 1, Data: answer, SourceURLs: attachment.Links(raw)}, usage: usage, detail: doc.MIME}, err
}
