package meter

import (
	"context"
	"errors"
	"lolo.local/contracts/modelpolicy"
	"sync"
)

type Budget struct {
	mu            sync.Mutex
	remaining     int64
	tools, rounds int
}

func NewBudget(tokens int64, tools, rounds int) *Budget {
	return &Budget{remaining: tokens, tools: tools, rounds: rounds}
}
func (b *Budget) Tool() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.tools <= 0 {
		return false
	}
	b.tools--
	return true
}

// Parallel calls reserve their maximum before submission. Unknown outcomes retain their reservation.
func (b *Budget) reserve(want, keep int64) (int64, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := min(want, b.remaining-keep)
	if n < 16 {
		return 0, false
	}
	b.remaining -= n
	return n, true
}
func (b *Budget) refund(n int64) { b.mu.Lock(); defer b.mu.Unlock(); b.remaining += max(0, n) }
func (b *Budget) Round() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.rounds <= 0 {
		return false
	}
	b.rounds--
	return true
}

type execKey struct{}
type execution struct {
	agent   string
	profile modelpolicy.Profile
	budget  *Budget
}

func ForAgent(ctx context.Context, id string, p modelpolicy.Profile, b *Budget) context.Context {
	return context.WithValue(ctx, execKey{}, execution{id, p, b})
}
func execInfo(ctx context.Context) execution { x, _ := ctx.Value(execKey{}).(execution); return x }

type callKey struct{}

var responseSlots = make(chan struct{}, 6)

func slot(ctx context.Context) (func(), error) {
	select {
	case responseSlots <- struct{}{}:
		return func() { <-responseSlots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

var ErrBudget = errors.New("question_budget_exhausted")
