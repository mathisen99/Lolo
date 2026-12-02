package meter

// Available returns the currently unreserved resources of this execution.
func (b *Budget) Available() (tokens int64, tools, rounds int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.remaining, b.tools, b.rounds
}

// Divide the research allocation before starting siblings. Keep capacity in the
// coordinator for its own tool work, publication and final response.
func (b *Budget) Branches(count int) []*Budget {
	if count == 0 {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	share := max(0, min(b.remaining/2, b.remaining-1536)) / int64(count)
	tools := max(0, b.tools-max(2, b.tools/3)) / count
	// Independent children share the available rounds fairly, with spare rounds
	// assigned in request order. A data-only task can finish without tool rounds.
	available := max(0, b.rounds-max(2, b.rounds/3))
	out := make([]*Budget, count)
	for i := range out {
		rounds := available / count
		if i < available%count {
			rounds++
		}
		out[i] = NewBudget(share, tools, rounds)
		b.remaining -= share
		b.tools -= tools
		b.rounds -= rounds
	}
	return out
}

// Reclaim only after the branch joins. Unsettled provider reservations remain spent.
func (b *Budget) Reclaim(child *Budget) {
	child.mu.Lock()
	tokens, tools, rounds := child.remaining, child.tools, child.rounds
	child.remaining, child.tools, child.rounds = 0, 0, 0
	child.mu.Unlock()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.remaining += tokens
	b.tools += tools
	b.rounds += rounds
}
