package state

import (
	"time"

	"lolo.local/irc-gateway/internal/addressing"
)

const imageSchema = `
CREATE TABLE IF NOT EXISTS image_uses (
 network TEXT NOT NULL, mask TEXT NOT NULL, at INTEGER NOT NULL, request TEXT NOT NULL, call TEXT NOT NULL,
 PRIMARY KEY(network,request,call)
);
CREATE INDEX IF NOT EXISTS image_window ON image_uses(network,mask,at);
PRAGMA user_version=5;`

const mediaQuotaSchema = `
CREATE INDEX IF NOT EXISTS billing_network_time ON billing_requests(network,at);
CREATE TABLE IF NOT EXISTS song_uses (
 network TEXT NOT NULL, person TEXT NOT NULL, at INTEGER NOT NULL, request TEXT NOT NULL,
 PRIMARY KEY(network,request)
);
CREATE INDEX IF NOT EXISTS song_window ON song_uses(network,person,at);`

func (s *Store) ReleaseUnsubmittedImage(request, call string) error {
	_, err := s.Exec("DELETE FROM image_uses WHERE network=? AND request=? AND call=?", s.Network, request, call)
	return err
}

// Reserve before submitting a billable operation. Ambiguous provider failures and
// interrupted requests retain their slot until the window expires.
func (s *Store) ReserveImage(mask, request, call string, now time.Time) (string, error) {
	if call == "" {
		return "not_permitted", nil
	}
	return s.reserveMedia(mask, request, call, now)
}

// A provider-approved revision of a song belongs to the same IRC request.
func (s *Store) ReserveSong(mask, request string, now time.Time) (string, error) {
	return s.reserveMedia(mask, request, "", now)
}

func (s *Store) reserveMedia(mask, request, imageCall string, now time.Time) (string, error) {
	host := addressing.Host(mask)
	if host == "" || request == "" {
		return "not_permitted", nil
	}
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
	start := now.Add(-12 * time.Hour).UnixMilli()
	if imageCall == "" {
		person := s.MemoryPerson("song-quota", host)
		var count int
		var reserved bool
		if err = tx.QueryRow(`SELECT count(*),count(CASE WHEN request=? THEN 1 END) FROM song_uses WHERE network=? AND person=? AND at>?`, request, s.Network, person, start).Scan(&count, &reserved); err != nil {
			return "", err
		}
		if reserved {
			return "ok", nil
		}
		if count >= 3 {
			return "song_limit_3_per_12h", nil
		}
		if _, err = tx.Exec("INSERT INTO song_uses VALUES(?,?,?,?)", s.Network, person, now.UnixMilli(), request); err != nil {
			return "", err
		}
		return "ok", tx.Commit()
	}
	// Existing image reservations retain the original mask for rolling updates.
	result, err := tx.Exec(`INSERT INTO image_uses(network,mask,at,request,call)
 SELECT ?,?,?,?,? WHERE (SELECT COUNT(*) FROM image_uses WHERE network=? AND substr(mask,instr(mask,'@')+1)=? AND at>?)<3`, s.Network, mask, now.UnixMilli(), request, imageCall, s.Network, host, start)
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
