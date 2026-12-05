package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

const preferencesSchema = `
CREATE TABLE IF NOT EXISTS reply_preferences(
 network TEXT NOT NULL REFERENCES networks(name),
 person TEXT NOT NULL, label TEXT NOT NULL, rule TEXT NOT NULL,
 PRIMARY KEY(network,person,label)
);
`

var ErrPreferenceLimit = errors.New("reply preferences exceed context budget")

func (s *Store) ReplyPreferences(ctx context.Context, mask string) (map[string]string, error) {
	return readPreferences(ctx, s.DB, s.Network, s.MemoryPerson("preferences", mask))
}

type preferenceReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func readPreferences(ctx context.Context, db preferenceReader, network, person string) (map[string]string, error) {
	return readRules(db.QueryContext(ctx, "SELECT label,rule FROM reply_preferences WHERE network=? AND person=?", network, person))
}

func readRules(rows *sql.Rows, err error) (map[string]string, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	prefs := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		prefs[k] = v
	}
	return prefs, rows.Err()
}

func (s *Store) SetPreference(ctx context.Context, actor, target, label, rule string) error {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := role(tx, s.Network, actor)
	if err != nil {
		return err
	}
	if r == "ignored" || (actor != target && r != "admin" && r != "owner") {
		return ErrDenied
	}
	person := s.MemoryPerson("preferences", target)
	if rule == "" {
		_, err = tx.ExecContext(ctx, "DELETE FROM reply_preferences WHERE network=? AND person=? AND label=?", s.Network, person, label)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO reply_preferences(network,person,label,rule) VALUES(?,?,?,?)
 ON CONFLICT(network,person,label) DO UPDATE SET rule=excluded.rule`, s.Network, person, label, rule)
	}
	if err != nil {
		return err
	}
	// Bound the serialized preferences included alongside the ask and recent history.
	if err := checkRuleBudget(readPreferences(ctx, tx, s.Network, person)); err != nil {
		return err
	}
	return tx.Commit()
}

func checkRuleBudget(prefs map[string]string, err error) error {
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(prefs)
	if err != nil {
		return err
	}
	if len(encoded) > 1200 || len(prefs) > 12 {
		return ErrPreferenceLimit
	}
	return nil
}
