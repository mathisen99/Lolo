package suno

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestFreshOriginalAfterTerminalFailure(t *testing.T) {
	const clipID = "c21d9153-5dfb-4170-aa25-4bf7bd5875cb"
	for _, tc := range []struct {
		name, createError, takeStatus  string
		retry, instrumental, reference bool
	}{
		{name: "both takes failed", takeStatus: "failed", retry: true},
		{name: "instrumental rejected", createError: "content_rejected", retry: true, instrumental: true},
		{name: "copyright rejection", createError: "copyright_violation", retry: true},
		{name: "uncertain submission", createError: "disconnect"},
		{name: "already accepted different payload", createError: "idempotency_key_reused"},
		{name: "insufficient credits", createError: "insufficient_credits"},
		{name: "still processing", takeStatus: "interrupted_wait"},
		{name: "completed", takeStatus: "complete"},
		{name: "one failed and one completed", takeStatus: "mixed"},
		{name: "source failed", takeStatus: "failed", reference: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := WithSongRequest(t.Context())
			var keys []string
			provider := callFunc(func(_ context.Context, p *mcp.CallToolParams) (*mcp.CallToolResult, error) {
				switch p.Name {
				case "account-usage":
					return &mcp.CallToolResult{StructuredContent: modelAccess{Allowed: []string{"v6"}}}, nil
				case "audio-create":
					key := p.Arguments.(map[string]any)["idempotency_key"].(string)
					keys = append(keys, key)
					if tc.createError == "disconnect" {
						return nil, errors.New("connection lost after submit")
					}
					if tc.createError != "" {
						return &mcp.CallToolResult{IsError: true, StructuredContent: map[string]string{"code": tc.createError}}, nil
					}
					return &mcp.CallToolResult{StructuredContent: clip{IDs: []string{clipID, "bc039d28-3ad3-4250-9c85-6cf54a2aa99d"}}}, nil
				case "audio-wait":
					if tc.takeStatus == "interrupted_wait" {
						return nil, context.DeadlineExceeded
					}
					first, second := tc.takeStatus, tc.takeStatus
					if tc.takeStatus == "mixed" {
						first, second = "failed", "complete"
					}
					return &mcp.CallToolResult{StructuredContent: clip{Clips: []clip{{ID: clipID, Status: first}, {ID: "bc039d28-3ad3-4250-9c85-6cf54a2aa99d", Status: second}}}}, nil
				default:
					t.Fatalf("unexpected tool %s", p.Name)
					return nil, nil
				}
			})
			first := Song{Title: "Thread", Style: "dub bass", Lyrics: "Daybreak finds the broken test"}
			if tc.instrumental {
				first.Lyrics, first.Instrumental = "", true
			}
			if tc.reference {
				first = Song{SourceURL: "https://suno.com/song/" + clipID, Description: "Keep the melody"}
			}
			_, err := generate(ctx, provider, "request", first)
			failure, _ := err.(*GenerationFailure)
			if tc.retry != (failure != nil && failure.RetryAvailable) {
				t.Fatalf("unexpected first result: %v", err)
			}
			revised := Song{Style: "drums in seven", Lyrics: "Two clocks slip a tick apart"}
			revised.Instrumental = tc.instrumental
			if tc.instrumental {
				revised.Lyrics = ""
			}
			if tc.retry {
				repeat := first
				repeat.Title = "Different title"
				repeat.Style += "!! "
				if !repeat.Instrumental {
					repeat.Lyrics += "!! "
				}
				if _, err := generate(ctx, provider, "request", repeat); err == nil || err.Error() != "suno_fresh_prompt_required" {
					t.Fatalf("unchanged brief consumed a second submission: %v", err)
				}
				_, err = generate(ctx, provider, "request", revised)
				failure, _ = err.(*GenerationFailure)
				if failure == nil || failure.RetryAvailable {
					t.Fatalf("missing terminal second failure: %v", err)
				}
			}
			if _, err := generate(ctx, provider, "request", revised); err == nil || err.Error() != "suno_generation_already_attempted" {
				t.Fatalf("unexpected extra submission: %v", err)
			}
			want := []string{"lolo:request"}
			if tc.retry {
				want = append(want, "lolo:request:retry")
			}
			if !slices.Equal(keys, want) {
				t.Fatalf("submission keys: %v", keys)
			}
		})
	}
}
