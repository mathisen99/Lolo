package state

import (
	"context"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"strings"
	"time"
)

const revisionSchema = `CREATE TABLE IF NOT EXISTS revision_targets(origin TEXT PRIMARY KEY REFERENCES page_requests(origin) ON DELETE CASCADE,url TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS artifact_receipts(network TEXT NOT NULL,build TEXT NOT NULL,kind TEXT NOT NULL,url TEXT NOT NULL,created INTEGER NOT NULL,PRIMARY KEY(network,build,url));
CREATE TABLE IF NOT EXISTS revision_receipts(build TEXT PRIMARY KEY,url TEXT NOT NULL);`

func (s *Store) OwnsPage(ctx context.Context, room, link string) bool {
	if !v1.PageURL(link) {
		return false
	}
	var ok bool
	// For pages from an older release accept only an exact successful tool receipt from this network's journal.
	e := s.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM page_receipts WHERE network=? AND room=? AND url=?) OR EXISTS(SELECT 1 FROM events WHERE component='ai' AND name='ai.tool_result' AND summary='publish_page finished' AND outcome='ok' AND lower(channel)=? AND body=? AND request_id IN (SELECT id FROM billing_requests WHERE network=?))`, s.Network, room, link, strings.ToLower(room), link, s.Network).Scan(&ok)
	return e == nil && ok
}

// Save a publication and any page ownership or revision record together.
// Retrying a receipt is safe if the original acknowledgment was lost.
func (s *Store) SaveArtifactReceipts(ctx context.Context, room, request, kind string, links []string, now time.Time) error {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, link := range links {
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO artifact_receipts VALUES(?,?,?,?,?)", s.Network, request, kind, link, now.UnixMilli()); err != nil {
			return err
		}
		switch kind {
		case toolspec.PublishPage.Name:
			if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO page_receipts(network,room,url,build,created) VALUES(?,?,?,?,?)", s.Network, room, link, request, now.UnixMilli()); err != nil {
				return err
			}
		case toolspec.RevisePage.Name:
			if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO revision_receipts VALUES(?,?)", request, link); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
