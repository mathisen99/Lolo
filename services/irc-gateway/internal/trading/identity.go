package trading

import (
	"database/sql"
	"errors"
	"strings"
)

// Player carries the live permission identity separately from the verified IRC account.
type Player struct {
	Mask, Nick, Account string
	OfflineTarget       bool // Owner is administering a known identity without a live account assertion.
}

var errRecovery = errors.New("game_wallet_recovery_needed")

// Legacy person keys stay with all their weeks, order IDs and idempotency receipts.
func (s *Service) walletPerson(tx *sql.Tx, room string, p Player, canEnroll bool) (string, error) {
	network := s.DB.Network
	if p.OfflineTarget {
		// An owner may manage an existing wallet by either its original identity
		// or its last verified mask, without creating or changing an account binding.
		var count int
		var person string
		err := tx.QueryRow(`SELECT count(*),coalesce(min(m.person),'')
			FROM paper_members m LEFT JOIN paper_identities b USING(network,room,person)
			WHERE m.network=? AND m.room=? AND (m.person=? OR b.live_mask=?)`,
			network, room, p.Mask, p.Mask).Scan(&count, &person)
		if err != nil {
			return "", err
		}
		switch count {
		case 1:
			return person, nil
		case 0: // A new wallet can use the normal guest enrollment checks.
		default:
			return "", errRecovery
		}
	}
	if p.Account != "" {
		var person string
		err := tx.QueryRow("SELECT person FROM paper_identities WHERE network=? AND room=? AND account=?", network, room, p.Account).Scan(&person)
		if err == nil {
			if canEnroll {
				_, err = tx.Exec("UPDATE paper_identities SET live_mask=? WHERE network=? AND room=? AND account=? AND live_mask<>?", p.Mask, network, room, p.Account, p.Mask)
			}
			return person, err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
	}
	// The gateway already case-folded the nick portion of the mask.
	nick, _, _ := strings.Cut(p.Mask, "!")
	var candidates, exact, bound int
	err := tx.QueryRow(`SELECT count(*),count(CASE WHEN m.person=? THEN 1 END),count(b.account)
		FROM paper_members m LEFT JOIN paper_identities b USING(network,room,person)
		WHERE m.network=? AND m.room=? AND (m.person=? OR instr(m.person,?)=1 OR instr(b.live_mask,?)=1)`,
		p.Mask, network, room, p.Mask, nick+"!", nick+"!").Scan(&candidates, &exact, &bound)
	if err != nil {
		return "", err
	}
	if candidates != exact || bound != 0 {
		return "", errRecovery
	}
	if p.Account != "" && canEnroll {
		_, err = tx.Exec("INSERT INTO paper_identities(network,room,person,account,live_mask) VALUES(?,?,?,?,?)", network, room, p.Mask, p.Account, p.Mask)
	}
	return p.Mask, err
}
