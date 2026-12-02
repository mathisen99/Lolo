// Package meter records each actual provider operation before and after submission.
// Settlement is independent of the IRC connection and reply delivery.
package meter

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"lolo.local/contracts/modelpolicy"
	"time"

	v1 "lolo.local/contracts/v1"
)

type Sink interface {
	Post(context.Context, string, any, any) error
}
type scope struct {
	request string
	sink    Sink
}
type scopeKey struct{}

func Bind(ctx context.Context, id string, enabled bool, sink Sink) context.Context {
	if !enabled {
		return ctx
	}
	return context.WithValue(ctx, scopeKey{}, scope{id, sink})
}

var ErrModelDenied = errors.New("model authorization no longer valid")

type Finish func(v1.MeterEvent)

func Begin(ctx context.Context, kind string) (Finish, error) {
	s, ok := ctx.Value(scopeKey{}).(scope)
	if !ok {
		return func(v1.MeterEvent) {}, nil
	}
	p, _ := ctx.Value(callKey{}).(modelpolicy.Profile)
	e := v1.MeterEvent{RequestID: s.request, ID: rand.Text(), Kind: kind, Phase: "begin", Agent: execInfo(ctx).agent, Model: p.Model, Effort: p.Effort}
	start, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var ack bool
	if err := s.sink.Post(start, "/v1/meter", e, &ack); err != nil {
		return nil, errors.New("usage_ledger_unavailable")
	}
	if !ack {
		return nil, ErrModelDenied
	}
	return func(result v1.MeterEvent) {
		result.ID = e.ID
		result.RequestID = e.RequestID
		result.Kind = e.Kind
		result.Agent = e.Agent
		result.Phase = "finish"
		for range 2 {
			finish, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			var ack bool
			err := s.sink.Post(finish, "/v1/meter", result, &ack)
			cancel()
			if err == nil && ack {
				return
			}
		}
		slog.Error("Usage settlement pending", "request", e.RequestID, "entry", e.ID, "kind", kind)
	}, nil
}
