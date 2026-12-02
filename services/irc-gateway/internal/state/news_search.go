package state

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode"

	v1 "lolo.local/contracts/v1"
)

type NewsQuery struct {
	Room, Source, Text string
	Since, Until       time.Time
	Limit              int
}
type NewsHit struct {
	Source    string `json:"source"`
	SourceID  string `json:"source_id"`
	URL       string `json:"url,omitempty"`
	Title     string `json:"title"`
	Summary   string `json:"publisher_summary,omitempty"`
	Published string `json:"published,omitempty"`
	First     string `json:"first_seen"`
}

const newsScope = "a.network=? AND a.room=? AND (?='' OR a.source=?) AND a.first<=? AND (CASE WHEN a.published>0 THEN a.published*1000 ELSE a.first END) BETWEEN ? AND ?"
const vectorJoin = " JOIN news_vectors v ON v.network=a.network AND v.digest=a.digest AND v.space=? AND v.model=? AND v.dimensions=? AND length(v.vector)=2048 "

func (q NewsQuery) scope(network string) []any {
	return []any{network, q.Room, q.Source, q.Source, q.Until.UnixMilli(), q.Since.UnixMilli(), q.Until.UnixMilli()}
}
func vectorArgs(args []any) []any {
	return append([]any{v1.NewsSpace, v1.NewsModel, v1.NewsDimensions}, args...)
}
func (s *Store) NewsHasVectors(ctx context.Context, q NewsQuery) (bool, error) {
	var found bool
	e := s.archive.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM news_items a"+vectorJoin+"WHERE "+newsScope+")", vectorArgs(q.scope(s.Network))...).Scan(&found)
	return found, e
}

type newsRank struct {
	id    int64
	score float64
}

func lexicalQuery(s string) string {
	words := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	var parts []string
	seen := map[string]bool{}
	for _, w := range words {
		if !seen[w] {
			seen[w] = true
			parts = append(parts, `"`+w+`"`)
		}
		if len(parts) >= 24 {
			break
		}
	}
	return strings.Join(parts, " OR ")
}

func (s *Store) SearchNews(ctx context.Context, q NewsQuery, queryVector []byte) ([]NewsHit, bool, error) {
	if q.Room == "" || q.Limit < 1 || q.Limit > 10 || q.Since.After(q.Until) {
		return nil, false, errors.New("invalid news query")
	}
	tx, e := s.archive.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return nil, false, e
	}
	defer tx.Rollback()
	args := q.scope(s.Network)
	scores := map[int64]float64{}
	phrase := strings.ToLower(strings.TrimSpace(q.Text))
	if expr := lexicalQuery(q.Text); expr != "" {
		rows, e := tx.QueryContext(ctx, "SELECT a.id,instr(lower(a.title),?)>0 AS exact FROM news_fts JOIN news_items a ON a.id=news_fts.rowid WHERE news_fts MATCH ? AND "+newsScope+" ORDER BY exact DESC,bm25(news_fts,5,1),a.first DESC,a.id LIMIT 64", append([]any{phrase, expr}, args...)...)
		if e != nil {
			return nil, false, e
		}
		rank := 0
		for rows.Next() {
			var id int64
			var exact bool
			if e = rows.Scan(&id, &exact); e != nil {
				rows.Close()
				return nil, false, e
			}
			rank++
			scores[id] = 1 / float64(20+rank)
			if exact {
				scores[id] += .05
			}
		}
		rows.Close()
		if e = rows.Err(); e != nil {
			return nil, false, e
		}
	}
	used := false
	if _, valid := v1.NewsSimilarity(queryVector, queryVector); valid {
		rows, e := tx.QueryContext(ctx, "SELECT a.id,v.vector FROM news_items a"+vectorJoin+"WHERE "+newsScope, vectorArgs(args)...)
		if e != nil {
			return nil, false, e
		}
		var candidates []newsRank
		for rows.Next() {
			var id int64
			var blob []byte
			if e = rows.Scan(&id, &blob); e != nil {
				rows.Close()
				return nil, false, e
			}
			if similarity, ok := v1.NewsSimilarity(queryVector, blob); ok {
				used = true
				if similarity >= 0.25 {
					candidates = append(candidates, newsRank{id, similarity})
				}
			}
		}
		rows.Close()
		if e = rows.Err(); e != nil {
			return nil, false, e
		}
		sortNews(candidates)
		for i, c := range candidates[:min(64, len(candidates))] {
			scores[c.id] += 1 / float64(21+i)
		}
	}
	var ranked []newsRank
	for id, score := range scores {
		ranked = append(ranked, newsRank{id, score})
	}
	sortNews(ranked)
	hits := []NewsHit{}
	urls := map[string]bool{}
	for _, r := range ranked {
		var h NewsHit
		var first, published int64
		e = tx.QueryRowContext(ctx, "SELECT source,source_id,url,title,summary,first,published FROM news_items WHERE id=?", r.id).Scan(&h.Source, &h.SourceID, &h.URL, &h.Title, &h.Summary, &first, &published)
		if e != nil {
			return nil, false, e
		}
		if h.URL != "" {
			if urls[h.URL] {
				continue
			}
			urls[h.URL] = true
		}
		h.First = time.UnixMilli(first).UTC().Format(time.RFC3339)
		if published > 0 {
			h.Published = time.Unix(published, 0).UTC().Format(time.RFC3339)
		}
		hits = append(hits, h)
		if len(hits) == q.Limit {
			break
		}
	}
	return hits, used, nil
}
func sortNews(rows []newsRank) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].score == rows[j].score {
			return rows[i].id < rows[j].id
		}
		return rows[i].score > rows[j].score
	})
}
