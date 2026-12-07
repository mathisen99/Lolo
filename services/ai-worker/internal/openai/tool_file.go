package openai

import (
	"context"
	"errors"
	"lolo.local/ai-worker/internal/features/artifacts"
	"lolo.local/ai-worker/internal/features/attachment"

	"lolo.local/ai-worker/internal/features/python"
	"lolo.local/ai-worker/internal/meter"
	v1 "lolo.local/contracts/v1"
	"strings"
	"time"
)

type filesKey struct{}

func requestFiles(ctx context.Context) *artifacts.Set {
	files, _ := ctx.Value(filesKey{}).(*artifacts.Set)
	return files
}

func (g *Generator) workFile(ctx context.Context, q v1.Request, a map[string]*string, auth func(string, string) error) (outcome, error) {
	op, src, name, code := *a["action"], *a["source"], *a["name"], *a["code"]
	s, _ := ctx.Value(filesKey{}).(*artifacts.Set)
	bad := errors.New("invalid_file_arguments")
	if s == nil {
		return outcome{}, bad
	}
	if e := auth(op, "request file "+op); e != nil {
		return outcome{}, e
	}
	var f artifacts.File
	switch op {
	case "import":
		if !attachment.Shared(q, src) {
			return outcome{}, errors.New("source_url_not_observed")
		}
		if name != "" || code != "" {
			return outcome{}, bad
		}
		file, e := g.fetch(ctx, src, attachment.MaxBytes)
		if e != nil {
			return outcome{}, e
		}
		d, e := attachment.IdentifyBounded(file, attachment.MaxBytes)
		if e != nil {
			return outcome{}, e
		}
		f = artifacts.File{Name: d.Name, MIME: d.MIME, Data: d.Data}
	case "generate":
		if !artifacts.ValidName(name) || !q.ToolAccess.Has("run_python", "offline") {
			return outcome{}, bad
		}
		var in [][]byte
		handles := strings.Fields(src)
		if len(handles) > 12 {
			return outcome{}, errors.New("too_many_input_files")
		}
		for _, handle := range handles {
			x, ok := s.Get(handle)
			if !ok {
				return outcome{}, bad
			}
			in = append(in, x.Data)
		}
		finish, e := meter.Begin(ctx, "local.python")
		if e != nil {
			return outcome{}, e
		}
		start := time.Now()
		o, e := python.RunFile(ctx, g.venv, code, in...)
		finish(v1.MeterEvent{Status: "measured", Units: 1, DurationMS: time.Since(start).Milliseconds()})
		if e != nil {
			return outcome{}, e
		}
		f, e = artifacts.Output(name, o.File)
		if e != nil {
			return outcome{}, e
		}
	case "publish":
		f, ok := s.Get(src)
		if !ok || !f.Generated || code != "" || name != "" {
			return outcome{}, bad
		}
		u, ok := g.images.(interface {
			UploadFile(context.Context, string, string, []byte) (string, error)
		})
		if !ok {
			return outcome{}, errors.New("file_publisher_unavailable")
		}
		link, e := s.Publish(src, func() (string, error) { return u.UploadFile(ctx, f.Name, f.MIME, f.Data) })
		if e != nil || !v1.ViewerURL(link) {
			return outcome{}, errors.New("file_publish_unconfirmed")
		}
		return outcome{fileHandle: src, result: v1.ToolResult{Status: "ok", Count: 1, Data: link}, detail: link}, nil
	default:
		return outcome{}, bad
	}
	h, e := s.Put(f)
	return outcome{result: v1.ToolResult{Status: "ok", Count: 1, Data: map[string]any{"handle": h, "name": f.Name, "bytes": len(f.Data), "type": f.MIME}}}, e
}
