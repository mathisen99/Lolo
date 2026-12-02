package state

import "time"

const imageSchema = `
CREATE TABLE IF NOT EXISTS image_uses (
 network TEXT NOT NULL, mask TEXT NOT NULL, at INTEGER NOT NULL, request TEXT NOT NULL, call TEXT NOT NULL,
 PRIMARY KEY(network,request,call)
);
CREATE INDEX IF NOT EXISTS image_window ON image_uses(network,mask,at);
PRAGMA user_version=5;`

func (s *Store) ReleaseUnsubmittedImage(request, call string) error {
	_, err := s.Exec("DELETE FROM image_uses WHERE network=? AND request=? AND call=?", s.Network, request, call)
	return err
}

// Reserve before submitting a billable operation. Ambiguous provider failures and
// interrupted requests retain their slot until the window expires.
func (s *Store) ReserveImage(mask, request, call string, now time.Time) (string, error) {
	tx, err := s.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	r, err := role(tx, s.Network, mask)
	if err != nil {
		return "", err
	}
	if r == "owner" || r == "admin" {
		return "ok", nil
	}
	if r != "normal" {
		return "not_permitted", nil
	}
	result, err := tx.Exec(`INSERT INTO image_uses(network,mask,at,request,call)
 SELECT ?,?,?,?,? WHERE (SELECT COUNT(*) FROM image_uses WHERE network=? AND mask=? AND at>?)<3`, s.Network, mask, now.UnixMilli(), request, call, s.Network, mask, now.Add(-12*time.Hour).UnixMilli())
	if err != nil {
		return "", err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return "", err
	}
	if n == 0 {
		return "image_limit_3_per_12h", nil
	}
	return "ok", tx.Commit()
}
