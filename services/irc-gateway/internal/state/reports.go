package state

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const reportsSchema = `
CREATE TABLE IF NOT EXISTS reports (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 network TEXT NOT NULL REFERENCES networks(name),
 kind TEXT NOT NULL CHECK(kind IN ('bug','feature')),
 description TEXT NOT NULL,
 reporter TEXT NOT NULL, reporter_nick TEXT NOT NULL, channel TEXT NOT NULL,
 request TEXT NOT NULL, created_at INTEGER NOT NULL,
 closed_at INTEGER, closed_by TEXT,
 UNIQUE(network,reporter,request,kind,description)
);
CREATE INDEX IF NOT EXISTS reports_network ON reports(network,id);
`

type Report struct {
	ID          int64  `json:"id"`
	Kind        string `json:"kind"`
	Description string `json:"description"`
	Reporter    string `json:"reporter"`
	Channel     string `json:"channel"`
	Status      string `json:"status"`
}

func (s *Store) SubmitReport(ctx context.Context, request, mask, nick, channel, kind, body string) (int64, error) {
	var id int64
	err := s.QueryRowContext(ctx, `INSERT INTO reports(network,kind,description,reporter,reporter_nick,channel,request,created_at)
 VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(network,reporter,request,kind,description) DO UPDATE SET request=excluded.request RETURNING id`,
		s.Network, kind, body, s.MemoryPerson("reports", mask), nick, channel, request, time.Now().UnixMilli()).Scan(&id)
	return id, err
}

func (s *Store) ListReports(ctx context.Context, kind, status string, after int64) ([]Report, int64, error) {
	const pageSize = 12
	rows, err := s.QueryContext(ctx, `SELECT id,kind,description,reporter_nick,channel,
 CASE WHEN closed_at IS NULL THEN 'open' ELSE 'closed' END FROM reports
 WHERE network=? AND id>? AND (?='' OR kind=?)
 AND (?='all' OR (closed_at IS NULL)=(?='open')) ORDER BY id LIMIT ?`,
		s.Network, after, kind, kind, status, status, pageSize+1)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Report{}
	for rows.Next() {
		if len(out) == pageSize {
			return out, out[len(out)-1].ID, nil
		}
		var r Report
		if err := rows.Scan(&r.ID, &r.Kind, &r.Description, &r.Reporter, &r.Channel, &r.Status); err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	return out, 0, rows.Err()
}

// CloseReports commits the entire selection together. On a missing report it
// returns its ID with sql.ErrNoRows. Retries preserve the first close receipt.
func (s *Store) CloseReports(ctx context.Context, mask string, ids []int64) (missing int64, err error) {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	at, actor := time.Now().UnixMilli(), s.MemoryPerson("reports", mask)
	for _, id := range ids {
		var found int64
		err := tx.QueryRowContext(ctx, `UPDATE reports SET closed_at=COALESCE(closed_at,?),
 closed_by=COALESCE(closed_by,?) WHERE network=? AND id=? RETURNING id`,
			at, actor, s.Network, id).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			return id, err
		}
		if err != nil {
			return 0, err
		}
	}
	return 0, tx.Commit()
}
