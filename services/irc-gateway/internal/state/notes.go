package state

import (
	"context"
	"database/sql"
	"time"
)

const noteSchema = `CREATE TABLE IF NOT EXISTS notes(id INTEGER PRIMARY KEY,network TEXT NOT NULL,room TEXT NOT NULL,author TEXT NOT NULL,scope TEXT NOT NULL,body TEXT NOT NULL,created INTEGER NOT NULL,origin TEXT NOT NULL, UNIQUE(network,room,author,origin,scope,body));
CREATE INDEX IF NOT EXISTS notes_room ON notes(network,room,scope,author);
CREATE TABLE IF NOT EXISTS page_receipts(network TEXT NOT NULL,room TEXT NOT NULL,url TEXT NOT NULL,build TEXT NOT NULL,created INTEGER NOT NULL,PRIMARY KEY(network,room,url));`

type Note struct {
	ID   int64  `json:"id"`
	Text string `json:"text"`
}

func (s *Store) Notes(ctx context.Context, room, mask, scope, find string) ([]Note, error) {
	rows, e := s.QueryContext(ctx, `SELECT id,body FROM notes WHERE network=? AND room=? AND scope=? AND (scope='channel' OR author=?) AND instr(lower(body),lower(?))>0 ORDER BY id DESC LIMIT 50`, s.Network, room, scope, mask, find)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Note{}
	for rows.Next() {
		var n Note
		if e = rows.Scan(&n.ID, &n.Text); e != nil {
			return nil, e
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
func (s *Store) ChangeNote(ctx context.Context, room, mask, scope, op, body, request string, id int64) (int64, error) {
	if op == "save" {
		err := s.QueryRowContext(ctx, `INSERT INTO notes(network,room,author,scope,body,created,origin) VALUES(?,?,?,?,?,?,?) ON CONFLICT(network,room,author,origin,scope,body) DO UPDATE SET origin=excluded.origin RETURNING id`, s.Network, room, mask, scope, body, time.Now().UnixMilli(), request).Scan(&id)
		return id, err
	}
	where := ` WHERE network=? AND room=? AND id=? AND scope=? AND (author=? OR (scope='channel' AND EXISTS(SELECT 1 FROM users WHERE network=notes.network AND mask=? AND role IN('admin','owner')))) RETURNING id`
	var row *sql.Row
	args := []any{s.Network, room, id, scope, mask, mask}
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
