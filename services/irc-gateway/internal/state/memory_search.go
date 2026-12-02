package state

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"

	v1 "lolo.local/contracts/v1"
)

var ErrAmbiguousSpeaker = errors.New("ambiguous speaker")

const historyPageSize = 6

type MemoryQuery struct {
	Room, Person, Nick, Topic, Exclude string
	From, Until                        time.Time
	Self                               bool
	View                               string
	Offset, Limit                      int
	MessageID                          string
}

type MemoryPage struct {
	Total            int
	Matches, Context []v1.Line
}

func (s *Store) Recall(ctx context.Context, q MemoryQuery) (MemoryPage, error) {
	var page MemoryPage
	base := "network=? AND room=? AND at>=? AND at<? AND msg<>?"
	baseArgs := []any{s.Network, q.Room, q.From.UnixMilli(), q.Until.UnixMilli(), q.Exclude}
	if q.Exclude != "" {
		// A late IRC event can carry a time before the ask. Keep later inserts
		// out of subsequent pages when the ask is already in this archive.
		base += " AND id <= COALESCE((SELECT id FROM memory WHERE network=? AND room=? AND msg=?),9223372036854775807)"
		baseArgs = append(baseArgs, s.Network, q.Room, q.Exclude)
	}
	filter := base
	args := append([]any(nil), baseArgs...)
	if q.MessageID != "" {
		filter += " AND msg=?"
		args = append(args, q.MessageID)
	}
	if q.Person != "" {
		filter += " AND person=?"
		args = append(args, q.Person)
	}
	if q.Nick != "" {
		filter += " AND nick_key=?"
		args = append(args, q.Nick)
	}
	if q.Topic != "" {
		terms := strings.FieldsFunc(q.Topic, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		if len(terms) == 0 {
			return page, nil
		}
		for i, term := range terms {
			terms[i] = "\"" + term + "\""
		}
		filter += " AND id IN (SELECT rowid FROM memory_search WHERE memory_search MATCH ?)"
		args = append(args, strings.Join(terms, " AND "))
	}

	// Counts, excerpts and neighbors must describe the same database snapshot.
	tx, err := s.archive.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if q.Nick != "" && q.Person == "" {
		var n int
		err = tx.QueryRowContext(ctx, "SELECT count(DISTINCT person) FROM memory WHERE network=? AND room=? AND nick_key=? AND at>=? AND at<?", s.Network, q.Room, q.Nick, q.From.UnixMilli(), q.Until.UnixMilli()).Scan(&n)
		if err != nil {
			return page, err
		}
		if n > 1 {
			return page, ErrAmbiguousSpeaker
		}
	}
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM memory WHERE "+filter, args...).Scan(&page.Total); err != nil {
		return page, err
	}
	if q.View == "count" || q.Offset >= page.Total {
		return page, nil
	}

	query := "SELECT " + memoryFields + " FROM memory WHERE " + filter
	switch q.View {
	case "", "newest":
		query += " ORDER BY at DESC,id DESC"
	case "oldest":
		query += " ORDER BY at,id"
	case "sample":
		// Interleave chronological buckets so the first page spans the period.
		query = "SELECT " + memoryFields + " FROM (SELECT " + memoryFields +
			", ntile(?) OVER (ORDER BY at,id) AS bucket FROM memory WHERE " + filter +
			") ORDER BY row_number() OVER (PARTITION BY bucket ORDER BY at,id),bucket"
		args = append([]any{historyPageSize}, args...)
	default:
		return page, errors.New("invalid history view")
	}
	limit := q.Limit
	if limit <= 0 {
		limit = historyPageSize
	}
	rows, err := tx.QueryContext(ctx, query+" LIMIT ? OFFSET ?", append(args, limit, q.Offset)...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	var anchor memoryLine
	seen := make(map[int64]bool)
	for rows.Next() {
		match, err := readMemory(rows)
		if err != nil {
			return page, err
		}
		if len(page.Matches) == 0 {
			anchor = match
		}
		page.Matches = append(page.Matches, match.line)
		seen[match.id] = true
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	if anchor.id != 0 && q.Topic != "" && !q.Self {
		for _, side := range []struct{ cmp, order string }{{"<", "at DESC,id DESC"}, {">", "at,id"}} {
			query := "SELECT " + memoryFields + " FROM memory WHERE " + base +
				" AND (at,id)" + side.cmp + "(?,?) ORDER BY " + side.order + " LIMIT 1"
			neighbor, err := readMemory(tx.QueryRowContext(ctx, query, append(baseArgs, anchor.at, anchor.id)...))
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return page, err
			}
			if !seen[neighbor.id] {
				page.Context = append(page.Context, neighbor.line)
			}
		}
	}
	return page, nil
}
