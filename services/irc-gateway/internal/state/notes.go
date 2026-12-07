package state

import (
	"context"
	"database/sql"
	"time"
)

const noteSchema = `CREATE TABLE IF NOT EXISTS notes(id INTEGER PRIMARY KEY,network TEXT NOT NULL,room TEXT NOT NULL,author TEXT NOT NULL,scope TEXT NOT NULL,body TEXT NOT NULL,created INTEGER NOT NULL,origin TEXT NOT NULL, UNIQUE(network,room,author,origin,scope,body));
CREATE INDEX IF NOT EXISTS notes_room ON notes(network,room,scope,author);
CREATE INDEX IF NOT EXISTS notes_personal_author ON notes(network,author,id) WHERE scope='personal';
CREATE TABLE IF NOT EXISTS page_receipts(network TEXT NOT NULL,room TEXT NOT NULL,url TEXT NOT NULL,build TEXT NOT NULL,created INTEGER NOT NULL,PRIMARY KEY(network,room,url));`

type Note struct {
	ID      int64  `json:"id"`
	Text    string `json:"text"`
	Channel string `json:"channel"`
}

type NotePage struct {
	Notes      []Note `json:"notes"`
	NextBefore int64  `json:"next_before,omitempty"`
}

func (s *Store) Notes(ctx context.Context, room, mask, scope, find string, before int64, authorOnly bool) (NotePage, error) {
	const pageSize = 50
	query := `SELECT id,body,room FROM notes WHERE network=?`
	args := []any{s.Network}
	switch scope {
	case "personal":
		query += ` AND scope='personal' AND author=?`
		args = append(args, mask)
	case "channel":
		if room == "" {
			return NotePage{}, ErrDenied
		}
		query += ` AND scope='channel'`
		if authorOnly {
			query += " AND author=?"
			args = append(args, mask)
		}
	default:
		return NotePage{}, ErrDenied
	}
	if room != "" {
		query += ` AND room=?`
		args = append(args, room)
	}
	if before > 0 {
		query += ` AND id<?`
		args = append(args, before)
	}
	rows, e := s.QueryContext(ctx, query+` AND instr(lower(body),lower(?))>0 ORDER BY id DESC LIMIT ?`, append(args, find, pageSize+1)...)
	if e != nil {
		return NotePage{}, e
	}
	defer rows.Close()
	page := NotePage{Notes: []Note{}}
	for rows.Next() {
		if len(page.Notes) == pageSize {
			page.NextBefore = page.Notes[pageSize-1].ID
			break
		}
		var n Note
		if e = rows.Scan(&n.ID, &n.Text, &n.Channel); e != nil {
			return NotePage{}, e
		}
		page.Notes = append(page.Notes, n)
	}
	return page, rows.Err()
}
func (s *Store) ChangeNote(ctx context.Context, room, mask, scope, op, body, request string, id int64, authorOnly bool) (int64, error) {
	if op == "save" {
		err := s.QueryRowContext(ctx, `INSERT INTO notes(network,room,author,scope,body,created,origin) VALUES(?,?,?,?,?,?,?) ON CONFLICT(network,room,author,origin,scope,body) DO UPDATE SET origin=excluded.origin RETURNING id`, s.Network, room, mask, scope, body, time.Now().UnixMilli(), request).Scan(&id)
		return id, err
	}
	where := ` WHERE network=? AND id=? AND scope=?`
	args := []any{s.Network, id, scope}
	if room != "" || !authorOnly || scope != "personal" {
		where += " AND room=?"
		args = append(args, room)
	}
	if authorOnly {
		where += " AND author=?"
		args = append(args, mask)
	} else {
		where += ` AND (author=? OR (scope='channel' AND (` + channelRoleSQL + `) IN('admin','owner','channel_admin')))`
		args = append(args, mask, room, s.Network, mask)
	}
	where += " RETURNING id"
	var row *sql.Row
	switch op {
	case "update":
		row = s.QueryRowContext(ctx, "UPDATE notes SET body=?"+where, append([]any{body}, args...)...)
	case "forget":
		row = s.QueryRowContext(ctx, "DELETE FROM notes"+where, args...)
	default:
		return 0, ErrDenied
	}
	e := row.Scan(&id)
	return id, e
}
