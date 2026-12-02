package openai

import (
	"context"
	"encoding/json"

	v1 "lolo.local/contracts/v1"
	"strings"
)

func (g *Generator) gameImages(ctx context.Context, q v1.Request, args json.RawMessage) ([][]byte, v1.ToolResult) {
	var a struct{ Images string }
	if json.Unmarshal(args, &a) != nil {
		return nil, v1.ToolResult{Status: "invalid_game_arguments"}
	}
	urls := strings.Fields(a.Images)
	if len(urls) > v1.MaxGameImages {
		return nil, v1.ToolResult{Status: "game_image_count_exceeded"}
	}
	var images [][]byte
	remaining := int64(v1.MaxGameImageBytes)
	for _, url := range urls {
		var data []byte
		if file, ok := requestFile(ctx, url); ok {
			data = file.Data
		} else {
			if !g.canReadSource(ctx, q, url) {
				return nil, v1.ToolResult{Status: "game_image_source_not_observed"}
			}
			f, err := g.fetch(ctx, url, remaining)
			if err != nil {
				return nil, v1.ToolResult{Status: "game_image_fetch_failed", Data: err.Error()}
			}
			data = f.Bytes
		}
		remaining -= int64(len(data))
		images = append(images, data)
		if !v1.ValidGameImages(images) {
			return nil, v1.ToolResult{Status: "invalid_game_image"}
		}
	}
	return images, v1.ToolResult{Status: "ok"}
}
