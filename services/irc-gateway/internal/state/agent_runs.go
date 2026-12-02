package state

import (
	"database/sql"
	"errors"
	"lolo.local/contracts/modelpolicy"
	v1 "lolo.local/contracts/v1"
)

// Register an authorized profile. A grant is spent only when a provider submission is recorded.
func (s *Store) RegisterAgent(request, mask string, l modelpolicy.Launch, defaultRoot bool, preferredGrant int64) error {
	if !l.Profile.Valid() {
		return ErrInvalidRule
	}
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := role(tx, s.Network, mask)
	if err != nil {
		return err
	}
	if r == "ignored" {
		return ErrDenied
	}
	var grant any
	ownerOnly := false
	if preferredGrant != 0 || (!defaultRoot && !l.Profile.Ordinary() && r != "owner") {
		var id int64
		err = tx.QueryRow(`SELECT id FROM model_grants WHERE network=? AND mask=? AND model=? AND effort=? AND active=1 AND (?=0 OR id=?) AND (remaining>0 OR EXISTS(SELECT 1 FROM model_uses WHERE request=? AND grant_id=model_grants.id)) ORDER BY id DESC LIMIT 1`, s.Network, mask, l.Profile.Model, l.Profile.Effort, preferredGrant, preferredGrant, request).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrDenied
		}
		if err != nil {
			return err
		}
		grant = id
	} else {
		ownerOnly = !defaultRoot && !l.Profile.Ordinary()
	}
	_, err = tx.Exec("INSERT INTO agent_runs VALUES(?,?,?,?,?,?,?,?,?)", request, l.Agent, l.Parent, l.Profile.Model, l.Profile.Effort, mask, grant, ownerOnly, "running")
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) FinishAgent(request, id, status string) error {
	_, err := s.Exec("UPDATE agent_runs SET status=? WHERE request=? AND id=? AND status='running'", status, request, id)
	return err
}

// The pending meter entry and grant reservation share the same transaction. Concurrent rounds and children share one question use.
func (s *Store) beginMeter(e v1.MeterEvent, version string) error {
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var same bool
	err = tx.QueryRow("SELECT kind=? AND agent=? AND requested_model=? AND effort=? FROM billing_calls WHERE request=? AND id=?", e.Kind, e.Agent, e.Model, e.Effort, e.RequestID, e.ID).Scan(&same)
	if err == nil {
		if !same {
			return ErrDenied
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if e.Agent == "router" || e.Agent == "progress" {
		expected := "openai.routing"
		if e.Agent == "progress" {
			expected = "openai.progress"
		}
		if e.Kind != expected || e.Model != modelpolicy.Luna || (e.Effort != "low" && !(e.Agent == "progress" && e.Effort == "none") && !(e.Agent == "router" && e.Effort == modelpolicy.ContextRouter().Effort)) {
			return ErrDenied
		}
	}
	if e.Agent != "" && e.Agent != "router" && e.Agent != "progress" {
		var mask, model, effort, status string
		var ownerOnly bool
		var grant sql.NullInt64
		err = tx.QueryRow("SELECT mask,model,effort,grant_id,owner_only,status FROM agent_runs WHERE request=? AND id=?", e.RequestID, e.Agent).Scan(&mask, &model, &effort, &grant, &ownerOnly, &status)
		if err != nil {
			return err
		}
		r, err := role(tx, s.Network, mask)
		if err != nil {
			return err
		}
		if status != "running" || r == "ignored" || ownerOnly && r != "owner" {
			return ErrDenied
		}
		if e.Kind == "openai.action_check" && (e.Agent != "main" || e.Model != modelpolicy.Luna || e.Effort != "low") {
			return ErrDenied
		}
		if e.Model != "" && e.Kind != "openai.action_check" && (model != e.Model || effort != e.Effort) {
			return ErrDenied
		}
		if grant.Valid && e.Model != "" && e.Kind != "openai.action_check" {
			var active bool
			var remaining, used int
			err = tx.QueryRow("SELECT active,remaining,EXISTS(SELECT 1 FROM model_uses WHERE request=? AND grant_id=?) FROM model_grants WHERE id=?", e.RequestID, grant.Int64, grant.Int64).Scan(&active, &remaining, &used)
			if err != nil {
				return err
			}
			if !active || used == 0 && remaining == 0 {
				return ErrDenied
			}
			if used == 0 {
				if _, err = tx.Exec("INSERT INTO model_uses VALUES(?,?)", e.RequestID, grant.Int64); err != nil {
					return err
				}
				if _, err = tx.Exec("UPDATE model_grants SET remaining=remaining-1 WHERE id=?", grant.Int64); err != nil {
					return err
				}
			}
		}
	}
	_, err = tx.Exec("INSERT INTO billing_calls(request,id,kind,status,prices,agent,requested_model,effort) VALUES(?,?,?,'pending',?,?,?,?) ON CONFLICT(request,id) DO NOTHING", e.RequestID, e.ID, e.Kind, version, e.Agent, e.Model, e.Effort)
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) releaseRejected(request string) error {
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const unused = `SELECT u.grant_id FROM model_uses u WHERE u.request=? AND NOT EXISTS(SELECT 1 FROM agent_runs a JOIN billing_calls b ON b.request=a.request AND b.agent=a.id WHERE a.request=u.request AND a.grant_id=u.grant_id AND b.requested_model<>'' AND b.kind<>'openai.action_check' AND b.status<>'rejected')`
	if _, err = tx.Exec("UPDATE model_grants SET remaining=remaining+1 WHERE id IN ("+unused+")", request); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM model_uses WHERE request=? AND grant_id IN ("+unused+")", request, request); err != nil {
		return err
	}
	return tx.Commit()
}

type AgentReport struct {
	ID, Parent, Model, Effort, Status, ActualModel string
	Calls, Output, NanoUSD, Unresolved             int64
}

func (s *Store) AgentReport(channel, request, which string) (string, []AgentReport, error) {
	id := request
	if which == "previous" || which == "latest_channel" {
		err := s.QueryRow(`SELECT r.id FROM billing_requests r JOIN agent_runs a ON a.request=r.id AND a.id='main' WHERE r.network=? AND r.channel=? COLLATE NOCASE AND r.id<>? AND (?='latest_channel' OR r.person=(SELECT person FROM billing_requests WHERE id=?)) AND EXISTS(SELECT 1 FROM delivered_answers d WHERE d.request=r.id) ORDER BY r.at DESC LIMIT 1`, s.Network, channel, request, which, request).Scan(&id)
		if err != nil {
			return "", nil, err
		}
	} else if which != "current" && which != "" {
		id = which
	}
	rows, err := s.Query(`SELECT a.id,a.parent,a.model,a.effort,a.status,COALESCE(MAX(CASE WHEN b.kind='openai.chat' THEN json_extract(b.tokens,'$[0].Model') END),''),count(b.id),coalesce(sum(b.output),0),coalesce(sum(b.nano_usd),0),coalesce(sum(b.incomplete),0) FROM agent_runs a JOIN billing_requests r ON r.id=a.request LEFT JOIN billing_calls b ON b.request=a.request AND b.agent=a.id WHERE r.network=? AND r.channel=? COLLATE NOCASE AND r.id=? AND (r.id=? OR EXISTS(SELECT 1 FROM delivered_answers d WHERE d.request=r.id)) GROUP BY a.id ORDER BY a.rowid`, s.Network, channel, id, request)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	var out []AgentReport
	for rows.Next() {
		var a AgentReport
		if err = rows.Scan(&a.ID, &a.Parent, &a.Model, &a.Effort, &a.Status, &a.ActualModel, &a.Calls, &a.Output, &a.NanoUSD, &a.Unresolved); err != nil {
			return "", nil, err
		}
		out = append(out, a)
	}
	return id, out, rows.Err()
}
