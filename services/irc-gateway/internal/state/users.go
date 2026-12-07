package state

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var ErrDenied = errors.New("permission denied")

type Actor struct{ Mask, Connection string }

func (s *Store) ClaimFile() string { return filepath.Join(s.Dir, "owner.pass") }
func (s *Store) PrepareClaim() error {
	var consumed bool
	if err := s.QueryRow("SELECT consumed FROM claim").Scan(&consumed); err != nil {
		return err
	}
	if consumed {
		err := os.Remove(s.ClaimFile())
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if b, err := os.ReadFile(s.ClaimFile()); err == nil && len(strings.TrimSpace(string(b))) >= 26 {
		return nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir, ".claim-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(rand.Text() + "\n")
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), s.ClaimFile())
}
func (s *Store) audit(tx *sql.Tx, a Actor, name, summary, detail string) error {
	return insert(tx, Event{Time: time.Now().UnixMilli(), Run: s.Run, Connection: a.Connection, Level: "INFO", Component: "access", Name: name, Summary: summary, Detail: detail})
}
func (s *Store) Claim(a Actor, pass string) error {
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var consumed bool
	if err = tx.QueryRow("SELECT consumed FROM claim").Scan(&consumed); err != nil {
		return err
	}
	if consumed {
		return ErrDenied
	}
	b, err := os.ReadFile(s.ClaimFile())
	if err != nil {
		return err
	}
	x, y := sha256.Sum256([]byte(strings.TrimSpace(string(b)))), sha256.Sum256([]byte(pass))
	if subtle.ConstantTimeCompare(x[:], y[:]) != 1 {
		return ErrDenied
	}
	if _, err = tx.Exec("DELETE FROM channel_admins WHERE network=? AND mask=?", s.Network, a.Mask); err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE claim SET consumed=1"); err == nil {
		_, err = tx.Exec("INSERT INTO users VALUES(?,?,'owner') ON CONFLICT(network,mask) DO UPDATE SET role='owner'", s.Network, a.Mask)
	}
	if err == nil {
		err = s.audit(tx, a, "owner.claim", "Owner claimed", a.Mask)
	}
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return os.Remove(s.ClaimFile())
}
func (s *Store) Rebind(mask string) error {
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old string
	if err = tx.QueryRow("SELECT mask FROM users WHERE network=? AND role='owner'", s.Network).Scan(&old); err != nil {
		return err
	}
	if old != mask {
		if _, err = tx.Exec("DELETE FROM users WHERE network=? AND mask=?", s.Network, mask); err != nil {
			return err
		}
		if _, err = tx.Exec("UPDATE users SET mask=? WHERE network=? AND role='owner'", mask, s.Network); err != nil {
			return err
		}
	}
	if err = s.audit(tx, Actor{}, "owner.rebind", "Owner rebound locally", old+" → "+mask); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) Observe(mask string) error {
	_, err := s.Exec("INSERT OR IGNORE INTO users VALUES(?,?,'normal')", s.Network, mask)
	return err
}

type queryer interface{ QueryRow(string, ...any) *sql.Row }

func role(db queryer, network, mask string) (string, error) {
	var r string
	err := db.QueryRow("SELECT role FROM users WHERE network=? AND mask=?", network, mask).Scan(&r)
	if errors.Is(err, sql.ErrNoRows) {
		return "normal", nil
	}
	return r, err
}
func (s *Store) Role(mask string) (string, error) { return role(s.DB, s.Network, mask) }
func (s *Store) SetRole(a Actor, target, newRole string) error {
	return s.setRole(a, target, newRole, true)
}

// Older workers cannot express which grants the owner intends to remove.
func (s *Store) SetLegacyRole(a Actor, target, newRole string) error {
	return s.setRole(a, target, newRole, false)
}

var ErrScopeRequired = errors.New("explicit scope required for channel admin changes")

func (s *Store) setRole(a Actor, target, newRole string, explicitScope bool) error {
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	actor, err := role(tx, s.Network, a.Mask)
	if err != nil {
		return err
	}
	old, err := role(tx, s.Network, target)
	if err != nil {
		return err
	}
	switch newRole {
	case "ignored", "normal", "admin", "delete":
	default:
		return ErrDenied
	}
	if old == "owner" || (actor != "owner" && (actor != "admin" || old == "admin" || newRole == "admin")) {
		return ErrDenied
	}
	// Only the owner may reset an identity that holds channel admin grants.
	if actor != "owner" || !explicitScope {
		var scoped bool
		if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM channel_admins WHERE network=? AND mask=?)", s.Network, target).Scan(&scoped); err != nil {
			return err
		}
		if scoped {
			if actor == "owner" {
				return ErrScopeRequired
			}
			return ErrDenied
		}
	}
	if newRole != "admin" {
		if _, err = tx.Exec("DELETE FROM channel_admins WHERE network=? AND mask=?", s.Network, target); err != nil {
			return err
		}
	}
	if newRole == "delete" {
		var r sql.Result
		r, err = tx.Exec("DELETE FROM users WHERE network=? AND mask=?", s.Network, target)
		if err == nil {
			if n, _ := r.RowsAffected(); n == 0 {
				return sql.ErrNoRows
			}
		}
	} else {
		_, err = tx.Exec("INSERT INTO users VALUES(?,?,?) ON CONFLICT(network,mask) DO UPDATE SET role=excluded.role", s.Network, target, newRole)
	}
	if err == nil && newRole == "ignored" {
		_, err = tx.Exec("DELETE FROM reminders WHERE network=? AND sender_mask=?", s.Network, target)
		if err == nil {
			_, err = tx.Exec("DELETE FROM page_requests WHERE network=? AND requester=?", s.Network, target)
		}
	}
	if err == nil {
		err = s.audit(tx, a, "user.role", "User role changed", a.Mask+" → "+target+" ("+newRole+")")
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
