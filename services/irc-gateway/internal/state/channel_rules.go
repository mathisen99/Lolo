package state

import "context"

const channelRulesSchema = `CREATE TABLE IF NOT EXISTS channel_rules(
 network TEXT NOT NULL REFERENCES networks(name), room TEXT NOT NULL,
 label TEXT NOT NULL, rule TEXT NOT NULL, PRIMARY KEY(network,room,label));`

const selectChannelRules = "SELECT label,rule FROM channel_rules WHERE network=? AND room=?"

func (s *Store) ChannelRules(ctx context.Context, room string) (map[string]string, error) {
	return readRules(s.QueryContext(ctx, selectChannelRules, s.Network, room))
}

// room is the case-folded key from the originating IRC session.
func (s *Store) SetChannelRule(ctx context.Context, actor, room, key, rule string) error {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := channelRole(tx, s.Network, actor, room)
	if err != nil {
		return err
	}
	if room == "" || !isRoomModerator(r) {
		return ErrDenied
	}
	if rule == "" {
		var removed string
		err = tx.QueryRowContext(ctx, "DELETE FROM channel_rules WHERE network=? AND room=? AND label=? RETURNING label", s.Network, room, key).Scan(&removed)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO channel_rules(network,room,label,rule) VALUES(?,?,?,?)
 ON CONFLICT(network,room,label) DO UPDATE SET rule=excluded.rule`, s.Network, room, key, rule)
	}
	if err != nil {
		return err
	}
	if err = checkRuleBudget(readRules(tx.QueryContext(ctx, selectChannelRules, s.Network, room))); err != nil {
		return err
	}
	return tx.Commit()
}
