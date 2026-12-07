package irc

import (
	"context"
	"strings"
	"time"

	"lolo.local/contracts/toolspec"
)

func (s *session) deliverTrades(ctx context.Context, now time.Time) error {
	if !s.ready || s.upstream.state == "disconnected" || s.sendingTrade || now.Before(s.nextTradeNotice) {
		return nil
	}
	s.nextTradeNotice = now.Add(3 * time.Second)
	for room := range s.info {
		if !s.allowsChannel(room) || s.members[room][s.fold(s.nick)] == "" {
			continue
		}
		rows, e := s.g.DB.QueryContext(ctx, "SELECT n.id,coalesce(b.live_mask,n.person),n.operation,n.body FROM paper_notices n LEFT JOIN paper_identities b USING(network,room,person) WHERE n.network=? AND n.room=? ORDER BY n.id LIMIT 6", s.g.DB.Network, room)
		if e != nil {
			return e
		}
		type notice struct {
			id               int64
			person, op, body string
		}
		var batch []notice
		for rows.Next() {
			var n notice
			if e = rows.Scan(&n.id, &n.person, &n.op, &n.body); e != nil {
				rows.Close()
				return e
			}
			batch = append(batch, n)
		}
		rows.Close()
		if e = rows.Err(); e != nil {
			return e
		}
		if len(batch) == 0 {
			continue
		}
		policy, e := s.g.DB.ToolPolicy()
		if e != nil {
			return e
		}
		line := "PRIVMSG " + room + " :"
		limit := s.channelLineLimit(room, room)
		var ids []any
		var bodies []string
		for _, n := range batch {
			role := "normal"
			if n.person != "" {
				role, e = s.g.DB.Role(n.person)
				if e != nil {
					return e
				}
			}
			if policy.Allows(role, toolspec.TradingGame.Name, n.op) {
				if len(bodies) > 0 && len(strings.Join(bodies, " | "))+len(n.body)+3 > limit {
					break
				}
				bodies = append(bodies, n.body)
			}
			ids = append(ids, n.id)
		}
		if len(ids) == 0 {
			continue
		}
		ack := func() error {
			_, err := s.g.DB.Exec("DELETE FROM paper_notices WHERE id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+")", ids...)
			return err
		}
		if len(bodies) == 0 {
			return ack()
		}
		select {
		case s.w.aiOut <- aiPacket{id: "trade-notice", line: line + strings.Join(bodies, " | "), ctx: ctx, written: ack}:
			s.sendingTrade = true
		default:
		}
		return nil
	}
	return nil
}
