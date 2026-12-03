package openai

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"lolo.local/ai-worker/internal/features/botbin"
	v1 "lolo.local/contracts/v1"
)

func (g *Generator) createScrimshaw(ctx context.Context, q v1.Request, score string, authorize func(string, string) error) (outcome, error) {
	if g.scrimshaw == nil {
		return outcome{}, errors.New("scrimshaw_unavailable")
	}
	ref := strings.TrimSpace(score)
	urlSource := strings.HasPrefix(ref, "https://") || strings.HasPrefix(ref, "http://")
	if urlSource && !g.canReadSource(ctx, q, ref) {
		return outcome{}, errors.New("source_url_not_observed")
	}
	if err := authorize("", ""); err != nil {
		return outcome{}, err
	}
	if urlSource {
		file, err := g.fetch(ctx, ref, botbin.MaxScrimshawScore)
		if err != nil {
			return outcome{result: v1.ToolResult{Status: "scrimshaw_source_unavailable", Data: err.Error()}}, nil
		}
		score = string(file.Bytes)
	} else if file, ok := requestFile(ctx, ref); ok {
		if len(file.Data) > botbin.MaxScrimshawScore {
			return outcome{result: v1.ToolResult{Status: "invalid_scrimshaw_score", Data: "The score exceeds 16 KiB."}}, nil
		}
		score = string(file.Data)
	}
	if len(score) > botbin.MaxScrimshawScore || strings.TrimSpace(score) == "" || !utf8.ValidString(score) ||
		strings.ContainsRune(score, 0) || !strings.HasPrefix(http.DetectContentType([]byte(score)), "text/plain") {
		return outcome{result: v1.ToolResult{Status: "invalid_scrimshaw_score", Data: "Use the raw UTF-8 score text, up to 16 KiB."}}, nil
	}
	receipt, err := g.scrimshaw.Publish(ctx, score)
	var invalid *botbin.InvalidScore
	if errors.As(err, &invalid) {
		return outcome{result: v1.ToolResult{Status: "invalid_scrimshaw_score", Data: invalid}}, nil
	}
	if err != nil {
		return outcome{}, err
	}
	return outcome{result: v1.ToolResult{Status: "ok", Count: 1, Data: receipt}, detail: receipt.URL}, nil
}
