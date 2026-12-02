// Package newsindex maintains embeddings independently of IRC and feed alert elections.
package newsindex

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

type Worker interface {
	EmbedNews(context.Context, v1.NewsEmbedRequest) (v1.NewsEmbeddings, error)
}
type Service struct {
	DB     *state.Store
	Worker Worker
	Daily  int64
}

func (s Service) embed(ctx context.Context, texts []string, kind, request string, now time.Time) ([][]byte, string) {
	if s.Worker == nil || s.Daily <= 0 {
		return nil, "disabled"
	}
	q := v1.NewsEmbedRequest{Space: v1.NewsSpace, Texts: texts}
	reserve := q.Reserve()
	if reserve == 0 {
		return nil, "invalid_input"
	}
	id, e := s.DB.ReserveNews(ctx, kind, reserve, s.Daily, now)
	if e != nil {
		return nil, "ledger_unavailable"
	}
	if id == "" {
		return nil, "deferred"
	}
	receipt := v1.MeterEvent{RequestID: request, ID: id, Kind: "openai.news_embedding_" + kind, Phase: "begin", Model: v1.NewsModel}
	if kind == "index" {
		receipt.RequestID = "news-" + id
		e = s.DB.BillRequest(receipt.RequestID, "FeedArchive!background@local", "", now)
	}
	if e == nil {
		e = s.DB.Meter(receipt)
	}
	if e != nil {
		_ = s.DB.SettleNews(id, "rejected", 0)
		return nil, "ledger_unavailable"
	}
	start := time.Now()
	call, stop := context.WithTimeout(ctx, 10*time.Second)
	r, err := s.Worker.EmbedNews(call, q)
	stop()
	status := r.Status
	if errors.Is(err, unixhttp.ErrEndpointMissing) {
		status = "not_submitted"
	} else if err != nil || r.Space != v1.NewsSpace {
		status = "unknown"
		r.Input = 0
	}
	if r.Input < 0 || r.Input > 1000000 {
		r.Input = 0
		status = "unknown"
	}
	if status == "ok" {
		if len(r.Vectors) != len(texts) || r.Input == 0 {
			status = "invalid_response"
		}
		for _, v := range r.Vectors {
			if _, valid := v1.NewsSimilarity(v, v); !valid {
				status = "invalid_response"
				break
			}
		}
	}
	switch status {
	case "not_submitted", "rejected", "unknown", "invalid_response", "ok":
	default:
		status = "unknown"
	}
	receipt.Phase = "finish"
	receipt.Status = "unknown"
	receipt.DurationMS = time.Since(start).Milliseconds()
	if r.Input > 0 {
		receipt.Status = "measured"
		receipt.Tokens = []v1.TokenMeter{{Model: v1.NewsModel, Input: r.Input}}
	} else if status == "rejected" {
		receipt.Status = "rejected"
	}
	if e = s.DB.SettleNews(id, status, r.Input); e != nil {
		slog.Warn("Could not settle news embedding budget")
	}
	if status == "not_submitted" {
		e = s.DB.NewsUnsubmitted(receipt.RequestID, receipt.ID)
	} else {
		e = s.DB.Meter(receipt)
	}
	if e != nil {
		slog.Warn("Could not settle news embedding receipt")
	}
	if status != "ok" {
		return nil, "embedding_unavailable"
	}
	return r.Vectors, "available"
}

func (s Service) Index(ctx context.Context, now time.Time) error {
	if s.Worker == nil || s.Daily <= 0 {
		return nil
	}
	claim, work, e := s.DB.ClaimNews(ctx, now)
	if e != nil || len(work) == 0 {
		return e
	}
	remaining, e := s.DB.NewsAllowance(ctx, s.Daily, now)
	if e != nil {
		return e
	}
	var texts []string
	var batch, skipped []state.NewsWork
	for _, w := range work {
		reserve := (v1.NewsEmbedRequest{Space: v1.NewsSpace, Texts: []string{w.Text}}).Reserve()
		if reserve > remaining {
			skipped = append(skipped, w)
			continue
		}
		batch = append(batch, w)
		texts = append(texts, w.Text)
		remaining -= reserve
	}
	if len(skipped) > 0 {
		if e = s.DB.FinishNews(ctx, claim, skipped, nil, now.Add(5*time.Minute)); e != nil {
			return e
		}
	}
	if len(batch) == 0 {
		return nil
	}
	vectors, mode := s.embed(ctx, texts, "index", "", now)
	retry := now.Add(15 * time.Minute)
	if mode == "deferred" {
		retry = now.Add(5 * time.Minute)
	}
	return s.DB.FinishNews(ctx, claim, batch, vectors, retry)
}
func (s Service) Run(ctx context.Context) {
	if e := s.DB.SeedNews(ctx); e != nil && ctx.Err() == nil {
		slog.Warn("Could not seed observed news snapshots")
	}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	var next time.Time
	for ctx.Err() == nil {
		for range 4 {
			added, e := s.DB.ImportNews(ctx)
			if e != nil && ctx.Err() == nil {
				slog.Warn("Could not import public feed items")
			}
			if !added || e != nil {
				break
			}
		}
		now := time.Now()
		if !now.Before(next) {
			if e := s.Index(ctx, now); e != nil && ctx.Err() == nil {
				slog.Warn("Could not refresh news embeddings")
			}
			next = now.Add(time.Minute)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
func (s Service) Search(ctx context.Context, q state.NewsQuery, request string) v1.ToolResult {
	status := "disabled"
	var vector []byte
	if s.Daily > 0 && s.Worker != nil && request != "" {
		found, e := s.DB.NewsHasVectors(ctx, q)
		if e != nil {
			return v1.ToolResult{Status: "unavailable"}
		}
		status = "no_indexed_vectors"
		if found {
			vectors, mode := s.embed(ctx, []string{q.Text}, "query", request, time.Now())
			status = mode
			if len(vectors) == 1 {
				vector = vectors[0]
			}
		}
	}
	hits, used, e := s.DB.SearchNews(ctx, q, vector)
	if e != nil {
		return v1.ToolResult{Status: "unavailable"}
	}
	mode := "lexical"
	if used {
		mode = "hybrid"
	} else if status == "available" {
		status = "no_valid_vectors"
	}
	var links []string
	for _, h := range hits {
		if h.URL != "" {
			links = append(links, h.URL)
		}
	}
	return v1.ToolResult{Status: "ok", Count: len(hits), ResourceURLs: links, Data: map[string]any{"items": hits, "retrieval": mode, "embedding_status": status}}
}
