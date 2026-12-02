package state

import (
	"context"
	"database/sql"
	"time"

	"lolo.local/contracts/toolspec"
)

const pageRequestSchema = `
CREATE TABLE IF NOT EXISTS page_requests (
 id INTEGER PRIMARY KEY AUTOINCREMENT, origin TEXT NOT NULL UNIQUE,
 network TEXT NOT NULL, room TEXT NOT NULL, channel TEXT NOT NULL, requester TEXT NOT NULL,
 nick TEXT NOT NULL, message_id TEXT NOT NULL, question TEXT NOT NULL, brief TEXT NOT NULL, expires INTEGER NOT NULL,
 status TEXT NOT NULL DEFAULT 'pending', approver TEXT NOT NULL DEFAULT '', build TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS page_requests_ready ON page_requests(network,status,expires);
`

type PageRequest struct {
	ID                                                                           int64
	Expires                                                                      int64
	Channel, Room, Requester, Nick, MessageID, Question, Brief, Approver, Target string
}

func (s *Store) RequestPage(ctx context.Context, p PageRequest, origin string, now time.Time) (int64, string, error) {
	var id int64
	var brief string
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return 0, "", err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `INSERT INTO page_requests(origin,network,room,channel,requester,nick,message_id,question,brief,expires)
 VALUES(?,?,?,?,?,?,?,?,?,?) ON CONFLICT(origin) DO NOTHING RETURNING id,brief`,
		origin, s.Network, p.Room, p.Channel, p.Requester, p.Nick, p.MessageID, p.Question, p.Brief, now.Add(24*time.Hour).UnixMilli()).Scan(&id, &brief)
	if err == sql.ErrNoRows {
		var target string
		err = tx.QueryRowContext(ctx, "SELECT id,brief,coalesce((SELECT url FROM revision_targets WHERE origin=p.origin),'') FROM page_requests p WHERE origin=? AND network=? AND room=? AND requester=?", origin, s.Network, p.Room, p.Requester).Scan(&id, &brief, &target)
		if err == nil && target != p.Target {
			return 0, "", ErrDenied
		}
		return id, brief, err
	}
	if err != nil {
		return 0, "", err
	}
	if p.Target != "" {
		if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO revision_targets VALUES(?,?)", origin, p.Target); err != nil {
			return 0, "", err
		}
	}
	return id, brief, tx.Commit()
}

const pageColumns = "id,channel,room,requester,nick,message_id,question,brief,approver,expires,coalesce((SELECT url FROM revision_targets t WHERE t.origin=page_requests.origin),'')"

func scanPage(row interface{ Scan(...any) error }) (PageRequest, error) {
	var p PageRequest
	err := row.Scan(&p.ID, &p.Channel, &p.Room, &p.Requester, &p.Nick, &p.MessageID, &p.Question, &p.Brief, &p.Approver, &p.Expires, &p.Target)
	return p, err
}
func (s *Store) PendingPage(room string, id int64, now time.Time) (PageRequest, error) {
	return scanPage(s.QueryRow("SELECT "+pageColumns+" FROM page_requests WHERE network=? AND room=? AND id=? AND status='pending' AND expires>?", s.Network, room, id, now.UnixMilli()))
}
func (s *Store) ApprovedPages(now time.Time) ([]PageRequest, error) {
	rows, err := s.Query("SELECT "+pageColumns+" FROM page_requests WHERE network=? AND status='approved' AND expires>? ORDER BY id", s.Network, now.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PageRequest
	for rows.Next() {
		p, err := scanPage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
func (s *Store) DecidePage(p PageRequest, mask, decision string, now time.Time) error {
	status := "approved"
	if decision == "decline" {
		status = "declined"
	} else if decision != "approve" {
		return ErrDenied
	}
	res, err := s.Exec(`UPDATE page_requests SET status=?,approver=? WHERE id=? AND room=? AND network=? AND status='pending' AND expires>?
 AND EXISTS(SELECT 1 FROM users WHERE network=page_requests.network AND mask=? AND role IN('admin','owner'))`, status, mask, p.ID, p.Room, s.Network, now.UnixMilli(), mask)
	return pageChanged(res, err)
}
func pageChanged(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return sql.ErrNoRows
	}
	return err
}

// Claim one build together with its original requester's ledger entry. A crash after this
// commit cannot launch the same submission a second time.
func (s *Store) StartPageBuild(p PageRequest, build string, now time.Time) error {
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	moderator, err := role(tx, s.Network, p.Approver)
	if err != nil {
		return err
	}
	requester, err := role(tx, s.Network, p.Requester)
	if err != nil {
		return err
	}
	if !toolspec.Admin.Allows(moderator) || requester == "ignored" {
		return ErrDenied
	}
	err = pageChanged(tx.Exec("UPDATE page_requests SET status='building',build=? WHERE network=? AND room=? AND id=? AND requester=? AND approver=? AND expires>? AND status='approved'", build, s.Network, p.Room, p.ID, p.Requester, p.Approver, now.UnixMilli()))
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO billing_requests VALUES(?,?,?,?,?,?,?)", build, s.Network, s.MemoryPerson("billing", p.Requester), p.Nick, p.Channel, s.Run, now.UnixMilli())
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) PageBuildAuthorized(id int64, build, requester string) bool {
	var ok bool
	err := s.QueryRow("SELECT EXISTS(SELECT 1 FROM page_requests WHERE network=? AND id=? AND build=? AND requester=? AND status='building')", s.Network, id, build, requester).Scan(&ok)
	return err == nil && ok
}

func (s *Store) EndPageBuild(id int64, build string, published bool) error {
	status := "ended"
	if published {
		status = "published"
	}
	_, err := s.Exec("UPDATE page_requests SET status=? WHERE network=? AND id=? AND build=? AND status='building'", status, s.Network, id, build)
	return err
}
