package state

import (
	"errors"

	"lolo.local/contracts/toolspec"
)

const toolPolicySchema = `
CREATE TABLE IF NOT EXISTS tool_policy (
 network TEXT NOT NULL REFERENCES networks(name),
 rule TEXT NOT NULL,
 minimum TEXT NOT NULL CHECK(minimum IN ('normal','admin','owner','off')),
 PRIMARY KEY(network,rule)
);
PRAGMA user_version=4;`

func (s *Store) ToolPolicy() (toolspec.Policy, error) {
	rows, err := s.Query("SELECT rule,minimum FROM tool_policy WHERE network=?", s.Network)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	policy := toolspec.Policy{}
	for rows.Next() {
		var rule string
		var minimum toolspec.Level
		if err = rows.Scan(&rule, &minimum); err != nil {
			return nil, err
		}
		policy[rule] = minimum
	}
	return policy, rows.Err()
}

var ErrInvalidRule = errors.New("unknown tool rule or invalid minimum role")

// Check the exact identity in the same transaction as the policy change and its audit.
func (s *Store) SetToolRule(actor Actor, rule, setting string) error {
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
	if _, ok := toolspec.Default(rule); !ok || (setting != "default" && !toolspec.Level(setting).Valid()) {
		return ErrInvalidRule
	}
	// Permission management must remain reachable by the owner through the same tool interface.
	if (rule == toolspec.PolicyChange.Name || rule == toolspec.PolicyList.Name) && setting != "owner" && setting != "default" {
		return ErrInvalidRule
	}
	if setting != "off" && setting != "default" && !toolspec.RoleFloor(rule).Allows(setting) {
		return ErrInvalidRule
	}
	if setting == "default" {
		_, err = tx.Exec("DELETE FROM tool_policy WHERE network=? AND rule=?", s.Network, rule)
	} else {
		_, err = tx.Exec("INSERT INTO tool_policy(network,rule,minimum) VALUES(?,?,?) ON CONFLICT(network,rule) DO UPDATE SET minimum=excluded.minimum", s.Network, rule, setting)
	}
	if err != nil {
		return err
	}
	if err = s.audit(tx, actor, "tool.policy", "Tool permission changed", rule+" = "+setting); err != nil {
		return err
	}
	return tx.Commit()
}
