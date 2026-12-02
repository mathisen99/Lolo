package openai

import (
	"context"
	"errors"
	"lolo.local/ai-worker/internal/features/transcript"
	v1 "lolo.local/contracts/v1"
	"strings"
	"sync"
)

type transcriptKey struct{}

func (g *Generator) readTranscript(ctx context.Context, q v1.Request, a map[string]*string, authorize func(string, string) error) (outcome, error) {
	src := *a["source"]
	if len(src) > 48000 {
		return outcome{}, errors.New("source_too_large")
	}
	quoted := !strings.HasPrefix(src, "https://") && !strings.HasPrefix(src, "http://")
	if quoted {
		ok := strings.Contains(q.Ask.Text, src)
		for _, l := range q.History {
			if strings.Contains(l.Text, src) {
				ok = true
			}
		}
		if !ok {
			return outcome{}, errors.New("use_observed_transcript_text")
		}
	}
	if e := authorize("", "timestamped transcript"); e != nil {
		return outcome{}, e
	}
	cache, _ := ctx.Value(transcriptKey{}).(*sync.Map)
	key := [2]string{src, *a["language"]}
	var r transcript.Result
	var e error
	if cache != nil {
		if v, ok := cache.Load(key); ok {
			r = v.(transcript.Result)
		}
	}
	if r.Cues == nil {
		r, e = transcript.Read(ctx, src, *a["language"], quoted)
		if e != nil && !quoted && transcript.VideoID(src) != "" {
			if b, ok := g.browser.(interface {
				Captions(context.Context, string, string) (transcript.Result, error)
			}); ok {
				r, e = b.Captions(ctx, src, *a["language"])
			}
		}
		if e != nil {
			return outcome{}, e
		}
		if cache != nil {
			cache.Store(key, r)
		}
	}
	r, e = transcript.Window(r, *a["start"], *a["end"], *a["find"], *a["cursor"])
	return outcome{result: v1.ToolResult{Status: "ok", Count: len(r.Cues), Data: r}}, e
}
