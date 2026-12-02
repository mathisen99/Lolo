package openai

import (
	"context"
	"errors"
	"unicode/utf8"

	"lolo.local/ai-worker/internal/features/botbin"
	v1 "lolo.local/contracts/v1"
)

func (g *Generator) createScrimshaw(ctx context.Context, score string, authorize func(string, string) error) (outcome, error) {
	if g.scrimshaw == nil {
		return outcome{}, errors.New("scrimshaw_unavailable")
	}
	if !utf8.ValidString(score) || len(score) > botbin.MaxScrimshawScore {
		return outcome{result: v1.ToolResult{Status: "invalid_scrimshaw_score", Data: "Submit a UTF-8 score of at most 16 KiB."}}, nil
	}
	if err := authorize("", ""); err != nil {
		return outcome{}, err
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
