package meter

import (
	"context"

	"github.com/openai/openai-go/v3/responses"
)

type searchAllowanceKey struct{}

// Each invocation already owns its first tool slot. The batch reserves extras
// after admitting all sibling calls, before starting any of their provider work.
type searchAllowance struct {
	extra int
	spent int
}

func ReserveSearch(ctx context.Context, b *Budget) (context.Context, func()) {
	const maxActions = 3
	b.mu.Lock()
	a := &searchAllowance{extra: min(maxActions-1, b.tools)}
	b.tools -= a.extra
	b.mu.Unlock()
	return context.WithValue(ctx, searchAllowanceKey{}, a), func() {
		b.mu.Lock()
		b.tools += a.extra - a.spent
		a.extra = a.spent
		b.mu.Unlock()
	}
}

// Only a complete provider response establishes the full list of actions.
// Billing uses the separate provider request counter in responseEvent.
func (a *searchAllowance) settle(r *responses.Response) {
	if r.Status != "completed" || !r.JSON.Output.Valid() {
		return
	}
	actions := 0
	for _, item := range r.Output {
		if item.Type == "web_search_call" {
			actions++
		}
	}
	a.spent = min(a.extra, max(0, actions-1))
}
