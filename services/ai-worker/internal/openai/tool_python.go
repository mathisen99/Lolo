package openai

import (
	"context"
	"errors"
	"lolo.local/ai-worker/internal/features/attachment"
	"lolo.local/ai-worker/internal/features/python"
	"lolo.local/ai-worker/internal/meter"
	v1 "lolo.local/contracts/v1"
	"time"
)

func (g *Generator) runPython(ctx context.Context, q v1.Request, code, mode string, authorize func(string, string) error) (outcome, error) {
	if mode != "offline" && mode != "network" {
		return outcome{}, errors.New("invalid_arguments")
	}
	if err := authorize(mode, "Python "+mode); err != nil {
		return outcome{}, err
	}
	finish, err := meter.Begin(ctx, "local.python")
	if err != nil {
		return outcome{}, err
	}
	start := time.Now()
	result, err := python.Run(ctx, g.venv, code, mode == "network", attachment.AvailableLinks(q))
	finish(v1.MeterEvent{Status: "measured", Units: 1, DurationMS: time.Since(start).Milliseconds()})
	return outcome{result: v1.ToolResult{Status: "ok", Count: 1, Data: result}}, err
}
