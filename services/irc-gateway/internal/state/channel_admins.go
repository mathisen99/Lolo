package state

import (
	"database/sql"
	"errors"

	"lolo.local/contracts/toolspec"
	"lolo.local/irc-gateway/internal/addressing"
)

const channelAdminsSchema = `CREATE TABLE IF NOT EXISTS channel_admins (
 network TEXT NOT NULL, mask TEXT NOT NULL, room TEXT NOT NULL,
 PRIMARY KEY(network,mask,room),
 FOREIGN KEY(network,mask) REFERENCES users(network,mask) ON DELETE CASCADE);`

// All room keys use the IRC network's negotiated case mapping. A persistent
// grant is tied to the same full identity as a network role.
const channelRoleSQL = `SELECT CASE WHEN u.role='normal' AND EXISTS(
 SELECT 1 FROM channel_admins c WHERE c.network=u.network AND c.mask=u.mask AND c.room=?)
 THEN 'channel_admin' ELSE u.role END FROM users u WHERE u.network=? AND u.mask=?`

func channelRole(db queryer, network, mask, room string) (string, error) {
	var r string
	err := db.QueryRow(channelRoleSQL, room, network, mask).Scan(&r)
	if errors.Is(err, sql.ErrNoRows) {
		return "normal", nil
	}
	return r, err
}

func (s *Store) ChannelRole(mask, room string) (string, error) {
	return channelRole(s.DB, s.Network, mask, room)
}

var ErrNetworkAdmin = errors.New("identity has a network-wide admin grant")

// only_channel atomically replaces broader admin grants at the owner's request.
func (s *Store) SetChannelAdmin(a Actor, target, room, assignment, scope string) error {
	if !addressing.Channel(room) || (scope != "channel" && scope != "only_channel") ||
		(assignment != "admin" && assignment != "normal" && assignment != "delete") ||
		(scope == "only_channel" && assignment != "admin") {
		return ErrDenied
	}
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	actor, err := role(tx, s.Network, a.Mask)
	if err != nil {
		return err
	}
	if actor != "owner" {
		return ErrDenied
	}
	old, err := role(tx, s.Network, target)
	if err != nil {
		return err
	}
	if old == "owner" || old == "ignored" {
		return ErrDenied
	}
	if old == "admin" && scope != "only_channel" {
		return ErrNetworkAdmin
	}
	if scope == "only_channel" {
		if _, err = tx.Exec("UPDATE users SET role='normal' WHERE network=? AND mask=? AND role='admin'", s.Network, target); err != nil {
			return err
		}
		if _, err = tx.Exec("DELETE FROM channel_admins WHERE network=? AND mask=? AND room<>?", s.Network, target, room); err != nil {
			return err
		}
	}
	if assignment == "admin" {
		if _, err = tx.Exec("INSERT OR IGNORE INTO users VALUES(?,?,'normal')", s.Network, target); err != nil {
			return err
		}
		_, err = tx.Exec("INSERT OR IGNORE INTO channel_admins(network,mask,room) VALUES(?,?,?)", s.Network, target, room)
	} else {
		_, err = tx.Exec("DELETE FROM channel_admins WHERE network=? AND mask=? AND room=?", s.Network, target, room)
	}
	if err != nil {
		return err
	}
	if err = s.audit(tx, a, "user.channel_role", "Channel admin assignment changed", a.Mask+" → "+target+" ("+assignment+" "+scope+" "+room+")"); err != nil {
		return err
	}
	return tx.Commit()
}

func isRoomModerator(r string) bool {
	return r == "owner" || r == "admin" || r == toolspec.ChannelAdmin
}
