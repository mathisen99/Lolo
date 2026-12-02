package state

import (
	"context"
	"database/sql"
	"errors"
	v1 "lolo.local/contracts/v1"
	"time"
)

// Inspect this identity's latest started request in the same channel, even if
// IRC delivery failed. Return statuses alone, never tool arguments or chat text.
func (s *Store) PreviousFailure(ctx context.Context, channel, mask, request string, now time.Time) (*v1.Attempt, error) {
	var id, status string
	err := s.QueryRowContext(ctx, `WITH previous AS (
 SELECT r.id FROM billing_requests r
 WHERE r.network=? AND r.person=? AND r.channel=? COLLATE NOCASE AND r.id<>? AND r.at>=?
 AND EXISTS(SELECT 1 FROM events e WHERE e.request_id=r.id AND e.component='ai'
 AND e.name IN ('ai.generating','ai.reply','ai.failure','ai.cancelled','ai.expired','ai.authorization','ai.tool_result'))
 ORDER BY r.at DESC,r.rowid DESC LIMIT 1
 )
 SELECT p.id, e.outcome FROM previous p JOIN events e ON e.request_id=p.id
 WHERE e.component='ai' AND e.outcome<>'' AND
 (e.name IN ('ai.failure','ai.cancelled','ai.expired') OR (e.name IN ('ai.authorization','ai.tool_result') AND e.outcome<>'ok'))
 ORDER BY (e.name IN ('ai.failure','ai.cancelled','ai.expired')) DESC,e.id DESC LIMIT 1`, s.Network, s.MemoryPerson("billing", mask), channel, request, now.Add(-30*time.Minute).UnixMilli()).Scan(&id, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.QueryContext(ctx, `SELECT summary,outcome,CASE WHEN name='ai.authorization' THEN detail ELSE '' END AS reason,count(*) FROM events
 WHERE request_id=? AND component='ai' AND name IN ('ai.tool_result','ai.authorization')
 GROUP BY summary,outcome,reason ORDER BY (outcome='ok'),max(id) DESC LIMIT 12`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &v1.Attempt{Outcome: diagnosticStatus(status)}
	for rows.Next() {
		var step v1.StepResult
		if err = rows.Scan(&step.Tool, &step.Outcome, &step.Reason, &step.Count); err != nil {
			return nil, err
		}
		if !v1.ValidActionScopeReason(step.Reason) {
			step.Reason = ""
		}
		step.Tool = diagnosticTool(step.Tool)
		step.Outcome = diagnosticStatus(step.Outcome)
		out.Steps = append(out.Steps, step)
	}
	return out, rows.Err()
}
