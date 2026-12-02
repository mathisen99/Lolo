package openai

import (
	"context"
	"errors"
	"lolo.local/ai-worker/internal/features/attachment"
	"lolo.local/ai-worker/internal/features/imaging"
	v1 "lolo.local/contracts/v1"
)

func (g *Generator) makeImage(ctx context.Context, q v1.Request, args map[string]*string, authorize func(string, string) error) (outcome, error) {
	source, prompt := *args["source"], *args["prompt"]
	if len(prompt) > 8000 || g.images == nil {
		return outcome{}, errors.New("invalid_image_request")
	}
	op := "create"
	if source != "none" {
		if !g.canReadSource(ctx, q, source) {
			return outcome{}, errors.New("use_shared_attachment_url")
		}
		op = "edit"
	}
	settings, err := imaging.Resolve(args, g.imageModel, op == "edit")
	if err != nil {
		return outcome{}, err
	}
	settings.SVGAuthor = g.model
	if err := authorize(op, settings.Detail(op)); err != nil {
		return outcome{}, err
	}
	var doc *attachment.Document
	if op == "edit" {
		d, err := g.readDocument(ctx, source)
		if err != nil {
			return outcome{}, err
		}
		if !d.Image() || d.MIME == "image/gif" {
			return outcome{}, errors.New("unsupported_edit_format")
		}
		doc = &d
	}
	link, usage, err := imaging.Make(ctx, g.client, settings, prompt, doc, g.images)
	data := map[string]string{"url": link, "model": settings.Model, "format": settings.Format}
	return outcome{result: v1.ToolResult{Status: "ok", Count: 1, Data: data}, usage: usage, detail: link}, err
}
