// Package feedwatch polls shared sources and evaluates only eligible positions.
package feedwatch

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"time"

	"lolo.local/contracts/modelpolicy"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

type Worker interface {
	FetchFeed(context.Context, v1.FeedFetch) (v1.FeedSnapshot, error)
	ClassifyFeed(context.Context, v1.FeedBatch) (v1.FeedVerdict, error)
}
type Poller struct {
	DB            *state.Store
	Worker        Worker
	Input, Output int64
}

func (p *Poller) Poll(ctx context.Context, now time.Time) error {
	sources, err := p.DB.DueFeeds(ctx, now)
	if err != nil {
		return err
	}
	for _, s := range sources {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := p.pollSource(ctx, s, now); err != nil {
			return err
		}
	}
	return nil
}
func (p *Poller) pollSource(ctx context.Context, s state.FeedSource, now time.Time) error {
	q := v1.FeedFetch{Source: s.Source, Limit: s.Limit}
	account, social := v1.ParseSocialSource(s.Source)
	if social {
		limit, err := p.socialSourceLimit(ctx, s.Source)
		if err != nil {
			return err
		}
		if limit == 0 {
			return p.DB.FeedFailed(s.Source, "not_permitted", now, now.Add(5*time.Minute))
		}
		s.Limit = limit
		q.Limit = limit
	}
	// HN's list validators cover the ranked IDs. Each story's score can
	// change independently, even when the IDs stay in the same order.
	if s.Source != v1.HackerNewsTop && s.Limit <= s.PreviousLimit {
		q.ETag = s.Snapshot.ETag
		q.Modified = s.Snapshot.Modified
	}
	snap, err := p.Worker.FetchFeed(ctx, q)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	delay := max(5*time.Minute, time.Duration(min(snap.RetryAfter, int64(1<<31)))*time.Second)
	if social && err == nil && snap.Failure == "" && snap.AccountSource != s.Source {
		snap.Failure = "social_account_unavailable"
	}
	if err != nil || snap.Failure != "" {
		reason := v1.FeedFailure(snap.Failure)
		// Posts can roll out of a busy timeline during a long outage. Keep
		// checking for recovery, respecting any longer publisher delay.
		ceiling := 6 * time.Hour
		if account.Platform == "x" {
			ceiling = 15 * time.Minute
		}
		backoff := min(ceiling, 5*time.Minute<<min(s.Failures, 7))
		return p.DB.FeedFailed(s.Source, reason, now, now.Add(max(delay, backoff)))
	}
	if snap.Unchanged {
		snap = s.Snapshot
	}
	if err = p.DB.FeedFetched(s, snap, now, now.Add(delay)); err != nil {
		return err
	}
	watches, err := p.DB.FeedWatches(ctx, s.Source, 0)
	if err != nil {
		return err
	}
	policy, err := p.DB.ToolPolicy()
	if err != nil {
		return err
	}
	for _, w := range watches {
		if w.Paused || w.Cutoff > s.Limit {
			continue
		}
		role, err := p.DB.ChannelRole(w.Owner, w.Room)
		if err != nil {
			return err
		}
		if !policy.Allows(role, toolspec.FeedWatches.Name, "create") {
			continue
		}
		if err := p.DB.QueueNews(ctx, w.Room, w.Source, w.Cutoff, snap.Items, now); err != nil {
			slog.Warn("Could not archive feed snapshot")
		}
		if w.Evaluated == now.UnixMilli() && w.Status == "watching" {
			continue
		}
		if err := p.evaluate(ctx, w, snap.Items, now); err != nil {
			return err
		}
	}
	return nil
}

func (p *Poller) evaluate(ctx context.Context, w state.FeedWatch, items []v1.FeedItem, now time.Time) error {
	var baseline []string
	if err := json.Unmarshal([]byte(w.Baseline), &baseline); err != nil {
		return err
	}
	if baseline == nil {
		baseline = state.QuietFeedBaseline(w, items, now)
		b, _ := json.Marshal(baseline)
		return p.DB.ReplaceFeedQueue(w, string(b), nil, "watching", now)
	}
	if _, social := v1.ParseSocialSource(w.Source); social {
		return p.evaluatePosts(ctx, w, items, baseline, now)
	}
	skip := map[string]bool{}
	for _, id := range baseline {
		skip[id] = true
	}
	recent, err := p.DB.RecentFeedArticles(now.Add(-7 * 24 * time.Hour))
	if err != nil {
		return err
	}
	eval := evaluation{poller: p, watch: w, at: now, recent: recent, status: "watching", resolved: map[string]string{}}
	for _, item := range items {
		if !w.Includes(item) || skip[item.ID] {
			continue
		}
		c := newCandidate(w, item)
		existing, delivered, e := p.DB.FeedArticle(c.id, c.url, w.Room)
		if e != nil {
			return e
		}
		if delivered {
			continue
		}
		match, known, e := p.DB.FeedDecision(c.key)
		if e != nil {
			return e
		}
		if !known {
			match, known = localMatch(w, item)
			if known {
				if e = p.DB.RememberFeedDecision(c.key, match); e != nil {
					return e
				}
			}
		}
		if known && !match {
			continue
		}
		c.match, c.known = match, known
		if existing != "" {
			c.event = existing
		} else {
			neighbors := eval.recent
			for _, earlier := range eval.pending {
				neighbors = append(neighbors, state.FeedArticle{Event: earlier.event, Title: earlier.item.Title, Summary: earlier.item.Summary})
			}
			exact, near := related(item, neighbors)
			c.near = near
			if exact != "" {
				c.event = exact
			}
		}
		if known && len(c.near) == 0 {
			if c.event != digest(c.url) && len(eval.pending) > 0 {
				if e = eval.flush(ctx); e != nil {
					return e
				}
				if older := eval.resolved[c.event]; older != "" {
					c.event = older
				}
			}
			if e = eval.remember(c, c.event); e != nil {
				return e
			}
			continue
		}
		eval.pending = append(eval.pending, c)
		if len(eval.pending) >= v1.FeedBatchLimit {
			if e = eval.flush(ctx); e != nil {
				return e
			}
		}
	}
	if err := eval.flush(ctx); err != nil {
		return err
	}
	return p.DB.ReplaceFeedQueue(w, w.Baseline, eval.alerts, eval.status, now)
}

// Related reports in the same batch can refer to an earlier candidate.
type evaluation struct {
	poller   *Poller
	watch    state.FeedWatch
	at       time.Time
	recent   []state.FeedArticle
	alerts   []state.FeedAlert
	pending  []candidate
	resolved map[string]string
	status   string
}

func (e *evaluation) flush(ctx context.Context) error {
	if len(e.pending) == 0 {
		return nil
	}
	err := e.decide(ctx, e.pending)
	e.pending = nil
	return err
}

func (e *evaluation) decide(ctx context.Context, group []candidate) error {
	batch := v1.FeedBatch{Topic: e.watch.Topic}
	for _, c := range group {
		b := v1.FeedCandidate{Title: c.item.Title, Summary: c.item.Summary}
		for _, n := range c.near {
			b.Nearby = append(b.Nearby, n.Title+" "+n.Summary)
		}
		batch.Candidates = append(batch.Candidates, b)
	}
	// Split before reserving if an otherwise valid batch exceeds the worker
	// request size or the network's entire configured input allowance.
	if len(group) > 1 && e.poller.Input > 0 && batch.InputReserve() > min(int64(16000), e.poller.Input) {
		mid := len(group) / 2
		if err := e.decide(ctx, group[:mid]); err != nil {
			return err
		}
		return e.decide(ctx, group[mid:])
	}
	verdict, st, err := e.poller.classify(ctx, batch, e.at)
	if err != nil {
		return err
	}
	if st != "" {
		e.status = st
	}
	for i, c := range group {
		event := c.event
		match := c.match
		if st == "" {
			d := verdict[i]
			if !c.known {
				match = d.Match
				if e := e.poller.DB.RememberFeedDecision(c.key, match); e != nil {
					return e
				}
			}
			if d.Same > 0 {
				event = c.near[d.Same-1].Event
			}
		}
		if !match {
			continue
		}
		// Earlier batch members may themselves have resolved to an older event.
		if canonical := e.resolved[event]; canonical != "" {
			event = canonical
		}
		e.resolved[c.event] = event
		if e := e.remember(c, event); e != nil {
			return e
		}
	}
	return nil
}

func (e *evaluation) remember(c candidate, event string) error {
	a := state.FeedArticle{Event: event, Title: c.item.Title, Summary: c.item.Summary}
	if err := e.poller.DB.RememberFeedArticle(c.id, c.url, a, e.at); err != nil {
		return err
	}
	e.recent = append(e.recent, a)
	e.alerts = append(e.alerts, state.FeedAlert{Event: event, Item: c.item})
	return nil
}

func (p *Poller) classify(ctx context.Context, b v1.FeedBatch, now time.Time) ([]v1.FeedDecision, string, error) {
	day := now.UTC().Format(time.DateOnly)
	in := b.InputReserve()
	cooling, e := p.DB.FeedCooling(now)
	if e != nil || cooling {
		return nil, "classification_unavailable", e
	}
	ok, e := p.DB.ReserveFeedTokens(day, in, v1.FeedOutputLimit, p.Input, p.Output)
	if e != nil || !ok {
		return nil, "budget_deferred", e
	}
	id := "feed-" + rand.Text()
	m := v1.MeterEvent{RequestID: id, ID: "classify", Kind: "openai.feed_classification", Phase: "begin", Model: modelpolicy.Helper().Model, Effort: "none"}
	if e = p.DB.BillRequest(id, "FeedWatch!background@local", "", now); e != nil {
		return nil, "", e
	}
	if e = p.DB.Meter(m); e != nil {
		return nil, "", e
	}
	result, err := p.Worker.ClassifyFeed(ctx, b)
	m.Phase = "finish"
	m.Status = "unknown"
	if result.Usage.Input > 0 {
		m.Status = "measured"
		m.Tokens = []v1.TokenMeter{result.Usage}
	}
	if e = p.DB.Meter(m); e != nil {
		return nil, "", e
	}
	if m.Status == "measured" {
		if e = p.DB.SettleFeedTokens(day, result.Usage.Input-in, result.Usage.Output-v1.FeedOutputLimit); e != nil {
			return nil, "", e
		}
	}
	if err != nil || len(result.Decisions) != len(b.Candidates) {
		return nil, "classification_unavailable", p.DB.CoolFeedClassifier(now.Add(time.Hour))
	}
	for i, d := range result.Decisions {
		if d.Same < 0 || d.Same > len(b.Candidates[i].Nearby) {
			return nil, "classification_unavailable", p.DB.CoolFeedClassifier(now.Add(time.Hour))
		}
	}
	return result.Decisions, "", nil
}
