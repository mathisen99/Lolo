package state

import (
	"context"
	"crypto/rand"
	"database/sql"
	v1 "lolo.local/contracts/v1"
	"time"
)

type NewsWork struct{ Hash, Text string }

func (s *Store) ClaimNews(ctx context.Context, now time.Time) (string, []NewsWork, error) {
	// Rank the backlog on the reader so an idle scan never holds the gateway writer.
	rows, e := s.archive.QueryContext(ctx, `SELECT a.digest,a.title,a.summary FROM news_items a LEFT JOIN news_vectors v ON v.network=a.network AND v.space=? AND v.digest=a.digest
 WHERE a.network=? AND (v.digest IS NULL OR ((v.vector IS NULL OR length(v.vector)<>? OR v.model<>? OR v.dimensions<>?) AND v.due<=?)) AND a.last>=?
 GROUP BY a.digest ORDER BY max(a.last) DESC,a.digest LIMIT ?`, v1.NewsSpace, s.Network, 4*v1.NewsDimensions, v1.NewsModel, v1.NewsDimensions, now.UnixMilli(), now.AddDate(0, 0, -30).UnixMilli(), v1.NewsBatch)
	if e != nil {
		return "", nil, e
	}
	var work []NewsWork
	for rows.Next() {
		var h, t, b string
		if e = rows.Scan(&h, &t, &b); e != nil {
			rows.Close()
			return "", nil, e
		}
		work = append(work, NewsWork{h, NewsText(t, b)})
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return "", nil, e
	}
	if len(work) == 0 {
		return "", nil, nil
	}
	tx, e := s.BeginTx(ctx, nil)
	if e != nil {
		return "", nil, e
	}
	defer tx.Rollback()
	claim := rand.Text()
	var claimed []NewsWork
	for _, i := range work {
		result, err := tx.ExecContext(ctx, `INSERT INTO news_vectors(network,space,digest,model,dimensions,claim,due)
 SELECT ?,?,?,?,?,?,? WHERE EXISTS(SELECT 1 FROM news_items WHERE network=? AND digest=?)
 ON CONFLICT(network,space,digest) DO UPDATE SET vector=NULL,model=excluded.model,dimensions=excluded.dimensions,claim=excluded.claim,due=excluded.due
 WHERE news_vectors.due<=? AND (news_vectors.vector IS NULL OR length(vector)<>? OR model<>excluded.model OR dimensions<>excluded.dimensions)`, s.Network, v1.NewsSpace, i.Hash, v1.NewsModel, v1.NewsDimensions, claim, now.Add(5*time.Minute).UnixMilli(), s.Network, i.Hash, now.UnixMilli(), 4*v1.NewsDimensions)
		if err != nil {
			return "", nil, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return "", nil, err
		}
		if n == 1 {
			claimed = append(claimed, i)
		}
	}
	return claim, claimed, tx.Commit()
}
func (s *Store) FinishNews(ctx context.Context, claim string, work []NewsWork, vectors [][]byte, retry time.Time) error {
	tx, e := s.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	for i, w := range work {
		var v []byte
		if len(vectors) == len(work) {
			if _, ok := v1.NewsSimilarity(vectors[i], vectors[i]); ok {
				v = vectors[i]
			}
		}
		if _, e = tx.ExecContext(ctx, "UPDATE news_vectors SET vector=?,claim='',due=? WHERE network=? AND space=? AND digest=? AND claim=?", v, retry.UnixMilli(), s.Network, v1.NewsSpace, w.Hash, claim); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (s *Store) ReserveNews(ctx context.Context, kind string, n, cap int64, now time.Time) (string, error) {
	if n <= 0 || cap < n {
		return "", nil
	}
	id := rand.Text()
	day := now.UTC().Format(time.DateOnly)
	r, e := s.ExecContext(ctx, `INSERT INTO news_embed_usage(id,network,day,kind,reserved,status,at)
 SELECT ?,?,?,?,?,'pending',? WHERE ?+(SELECT coalesce(sum(coalesce(tokens,reserved)),0) FROM news_embed_usage WHERE network=? AND day=?)<=? AND NOT EXISTS(SELECT 1 FROM news_embed_usage WHERE network=? AND status IN ('unknown','invalid_response','rejected','not_submitted') AND at>?)`, id, s.Network, day, kind, n, now.UnixMilli(), n, s.Network, day, cap, s.Network, now.Add(-time.Minute).UnixMilli())
	if e != nil {
		return "", e
	}
	count, e := r.RowsAffected()
	if count == 0 {
		return "", e
	}
	return id, e
}
func (s *Store) SettleNews(id, status string, input int64) error {
	var tokens, cost sql.NullInt64
	if input > 0 || status == "rejected" || status == "not_submitted" {
		tokens = sql.NullInt64{Int64: input, Valid: true}
		cost = sql.NullInt64{Int64: input * v1.NewsNanoPerToken, Valid: true}
	}
	_, e := s.Exec("UPDATE news_embed_usage SET tokens=?,cost_nano=?,status=? WHERE network=? AND id=? AND status='pending'", tokens, cost, status, s.Network, id)
	return e
}

func (s *Store) NewsAllowance(ctx context.Context, cap int64, now time.Time) (int64, error) {
	var allocated int64
	err := s.QueryRowContext(ctx, "SELECT coalesce(sum(coalesce(tokens,reserved)),0) FROM news_embed_usage WHERE network=? AND day=?", s.Network, now.UTC().Format(time.DateOnly)).Scan(&allocated)
	return max(0, cap-allocated), err
}

// Remove a provisional provider receipt only when the worker definitely made no submission.
func (s *Store) NewsUnsubmitted(request, id string) error {
	_, err := s.Exec("DELETE FROM billing_calls WHERE request=? AND id=? AND kind IN ('openai.news_embedding_index','openai.news_embedding_query') AND status='pending'", request, id)
	return err
}
