package suno

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type callFunc func(context.Context, *mcp.CallToolParams) (*mcp.CallToolResult, error)

func (f callFunc) CallTool(ctx context.Context, p *mcp.CallToolParams) (*mcp.CallToolResult, error) {
	return f(ctx, p)
}

func TestTakeReceiptsAndInterruptedWait(t *testing.T) {
	const first = "c21d9153-5dfb-4170-aa25-4bf7bd5875cb"
	const second = "bc039d28-3ad3-4250-9c85-6cf54a2aa99d"
	for _, interruptWaitAt := range []int{0, 1, 2} {
		var creates, waits int
		provider := callFunc(func(ctx context.Context, p *mcp.CallToolParams) (*mcp.CallToolResult, error) {
			args := p.Arguments.(map[string]any)
			switch p.Name {
			case "account-usage":
				return &mcp.CallToolResult{StructuredContent: map[string]any{"allowed_models": []string{"v6-mini", "v6", "v6-wild"}}}, nil
			case "audio-create":
				creates++
				if args["idempotency_key"] != "lolo:question" || args["lyrics"] != "Sail home" || args["style"] != "folk" || args["model"] != "v6" {
					t.Fatal(args)
				}
				data, _ := json.Marshal(map[string]any{"clip_ids": []string{first, second}})
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(data)}, &mcp.TextContent{Text: "Two takes."}}}, nil
			case "audio-wait":
				waits++
				if args["until"] != "complete" {
					t.Fatal(args)
				}
				if waits == interruptWaitAt {
					return nil, errors.New("closed")
				}
				if waits == 2 {
					return &mcp.CallToolResult{StructuredContent: map[string]any{"clips": []clip{{ID: first, Status: "complete", Title: "Sail Home"}}}}, nil
				}
				return &mcp.CallToolResult{StructuredContent: map[string]any{"clips": []clip{{ID: first, Status: "streaming", Title: "Sail Home"}, {ID: second, Status: "error"}}}}, nil
			default:
				t.Fatal(p.Name)
				return nil, nil
			}
		})
		song := Song{Style: "folk", Lyrics: "Sail home"}
		got, err := generate(context.Background(), provider, "question", song)
		if err != nil || len(got) != 2 || got[0].URL != "https://suno.com/song/"+first || creates != 1 {
			t.Fatal(got, err, creates, waits)
		}
		if interruptWaitAt == 1 {
			if waits != 1 || got[0].Status != "submitted" || got[1].Status != "submitted" {
				t.Fatal(got, waits)
			}
			continue
		}
		status := "complete"
		if interruptWaitAt == 2 {
			status = "streaming"
		}
		if waits != 2 || got[0].Title != "Sail Home" || got[0].Status != status || got[1].URL != "" || got[1].Status != "failed" {
			t.Fatal(got, waits)
		}
	}
}
