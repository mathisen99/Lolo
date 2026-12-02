package state

import (
	"database/sql"
	"errors"
	"lolo.local/contracts/modelpolicy"
	"strconv"
)

const agentSchema = `
CREATE TABLE IF NOT EXISTS model_defaults(network TEXT PRIMARY KEY,model TEXT NOT NULL,effort TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS model_grants(id INTEGER PRIMARY KEY,network TEXT NOT NULL,mask TEXT NOT NULL,model TEXT NOT NULL,effort TEXT NOT NULL,automatic INTEGER NOT NULL,remaining INTEGER NOT NULL CHECK(remaining>=0),active INTEGER NOT NULL DEFAULT 1);
CREATE INDEX IF NOT EXISTS model_identity ON model_grants(network,mask,active);
CREATE TABLE IF NOT EXISTS agent_runs(request TEXT NOT NULL REFERENCES billing_requests(id),id TEXT NOT NULL,parent TEXT NOT NULL,model TEXT NOT NULL,effort TEXT NOT NULL,mask TEXT NOT NULL,grant_id INTEGER REFERENCES model_grants(id),owner_only INTEGER NOT NULL,status TEXT NOT NULL,PRIMARY KEY(request,id));
CREATE TABLE IF NOT EXISTS model_uses(request TEXT NOT NULL,grant_id INTEGER NOT NULL,PRIMARY KEY(request,grant_id));
CREATE TABLE IF NOT EXISTS delivered_answers(request TEXT PRIMARY KEY REFERENCES billing_requests(id));
CREATE INDEX IF NOT EXISTS agent_billing ON billing_calls(request,agent);
PRAGMA user_version=8;`

func (s *Store) ModelDefault() (modelpolicy.Profile, error) {
	var p modelpolicy.Profile
	err := s.QueryRow("SELECT model,effort FROM model_defaults WHERE network=?", s.Network).Scan(&p.Model, &p.Effort)
	if errors.Is(err, sql.ErrNoRows) {
		return modelpolicy.Default(), nil
	}
	return p, err
}

type Grant struct {
	ID int64
	modelpolicy.Profile
	Automatic bool
	Remaining int
	Uncertain int
}

func (s *Store) ModelGrants(mask string) ([]Grant, error) {
	rows, err := s.Query("SELECT id,model,effort,automatic,remaining,(SELECT count(DISTINCT a.request) FROM agent_runs a JOIN billing_calls b ON b.request=a.request AND b.agent=a.id WHERE a.grant_id=model_grants.id AND b.status IN ('pending','unknown') AND b.requested_model<>'') FROM model_grants WHERE network=? AND mask=? AND active=1 ORDER BY id DESC", s.Network, mask)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var grants []Grant
	for rows.Next() {
		var g Grant
		if err = rows.Scan(&g.ID, &g.Model, &g.Effort, &g.Automatic, &g.Remaining, &g.Uncertain); err != nil {
			return nil, err
		}
		grants = append(grants, g)
	}
	return grants, rows.Err()
}
func (s *Store) ModelChange(actor Actor, target, action string, p modelpolicy.Profile, questions, mode string) error {
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := role(tx, s.Network, actor.Mask)
	if err != nil {
		return err
	}
	if r != "owner" {
		return ErrDenied
	}
	if !p.Valid() {
		return ErrInvalidRule
	}
	switch action {
	case "default":
		if target != "" || questions != "" || mode != "" {
			return ErrInvalidRule
		}
		_, err = tx.Exec("INSERT INTO model_defaults VALUES(?,?,?) ON CONFLICT(network) DO UPDATE SET model=excluded.model,effort=excluded.effort", s.Network, p.Model, p.Effort)
	case "grant", "revoke":
		if target == "" {
			return ErrInvalidRule
		}
		if _, err = tx.Exec("UPDATE model_grants SET active=0 WHERE network=? AND mask=? AND model=? AND effort=? AND active=1", s.Network, target, p.Model, p.Effort); err != nil {
			return err
		}
		if action == "grant" {
			n, e := strconv.Atoi(questions)
			if e != nil || n <= 0 || (mode != "auto" && mode != "manual") {
				return ErrInvalidRule
			}
			_, err = tx.Exec("INSERT INTO model_grants(network,mask,model,effort,automatic,remaining) VALUES(?,?,?,?,?,?)", s.Network, target, p.Model, p.Effort, mode == "auto", n)
		} else if questions != "" || mode != "" {
			return ErrInvalidRule
		}
	default:
		return ErrInvalidRule
	}
	if err != nil {
		return err
	}
	if err = s.audit(tx, actor, "model.settings", "Model settings changed", action+" "+p.Model+" "+p.Effort+" "+mode+" "+questions); err != nil {
		return err
	}
	return tx.Commit()
}
