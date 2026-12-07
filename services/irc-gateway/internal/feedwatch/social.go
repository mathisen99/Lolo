package feedwatch

import (
	"context"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A revoked watch cannot authorize another read of the account.
func (p *Poller) socialSourceLimit(ctx context.Context, source string) (int, error) {
	watches, err := p.DB.FeedWatches(ctx, source, 0)
	if err != nil {
		return 0, err
	}
	policy, err := p.DB.ToolPolicy()
	if err != nil {
		return 0, err
	}
	limit := 0
	for _, w := range watches {
		if w.Paused {
			continue
		}
		role, err := p.DB.ChannelRole(w.Owner, w.Room)
		if err != nil {
			return 0, err
		}
		if policy.Allows(role, toolspec.FeedWatches.Name, "create") {
			limit = max(limit, w.Cutoff)
		}
	}
	return limit, nil
}

// Match each distinct authored post, even when two posts use identical wording.
// Social matching runs entirely in the gateway on phrases saved at setup.
func (p *Poller) evaluatePosts(ctx context.Context, w state.FeedWatch, items []v1.FeedItem, baseline []string, now time.Time) error {
	var floor int64
	quiet := make(map[string]bool, len(baseline))
	for _, id := range baseline {
		quiet[id] = true
		if date, ok := strings.CutPrefix(id, "before/"); ok {
			floor, _ = strconv.ParseInt(date, 10, 64)
		}
	}
	terms := phrases(w.Terms)
	if len(terms) == 0 && w.Topic != "" {
		terms = []string{strings.Join(words(w.Topic), " ")}
	}
	var alerts []state.FeedAlert
	for _, item := range items {
		if item.Position > w.Cutoff || item.Published < floor || quiet[item.ID] {
			continue
		}
		if w.Topic != "" && !slices.ContainsFunc(terms, feedPhraseMatcher(item)) {
			continue
		}
		alerts = append(alerts, state.FeedAlert{Event: digest("social-post", w.Source, item.ID), Item: item})
	}
	return p.DB.ReplaceFeedQueue(w, w.Baseline, alerts, "watching", now)
}
