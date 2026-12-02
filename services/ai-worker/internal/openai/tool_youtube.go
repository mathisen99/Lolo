package openai

import (
	"context"
	"fmt"
	"lolo.local/ai-worker/internal/features/youtube"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
)

func (g *Generator) readYouTube(ctx context.Context, name string, args map[string]*string, authorize func(string, string) error) (outcome, error) {
	var req youtube.Request
	var err error
	switch name {
	case toolspec.YouTubeSearch.Name:
		req, err = youtube.Search(*args["kind"], *args["query"], *args["channel_id"], *args["order"], *args["page"])
	case toolspec.YouTubeLookup.Name:
		req, err = youtube.Lookup(*args["kind"], *args["target"], *args["page"])
	case toolspec.YouTubeComments.Name:
		req, err = youtube.Comments(*args["mode"], *args["target"], *args["terms"], *args["page"])
	}
	if err != nil {
		return outcome{}, err
	}
	if err = authorize("", req.Label()); err != nil {
		return outcome{}, err
	}
	page, err := g.youtube.Read(ctx, req)
	if err != nil {
		return outcome{detail: req.Label()}, err
	}
	return outcome{result: v1.ToolResult{Status: "ok", Count: len(page.Items), Data: page}, detail: fmt.Sprintf("%s (%d results)", req.Label(), len(page.Items))}, nil
}
