package state

import (
	"context"
	"encoding/json"
	"time"
)

const answerSourcesSchema = `CREATE TABLE IF NOT EXISTS answer_sources (
 memory_id INTEGER PRIMARY KEY REFERENCES memory(id) ON DELETE CASCADE, urls TEXT NOT NULL);`

type AnswerSources struct {
	MessageID, Text string
	URLs            []string
}

// A reply without recorded links is still a match. Falling back to an older
// sourced reply would attribute the wrong evidence to it.
func (s *Store) SourcesForAnswer(ctx context.Context, room, messageID string, at time.Time) (AnswerSources, error) {
	query := `SELECT m.msg,m.body,COALESCE(ref.urls,'[]')
 FROM memory m LEFT JOIN answer_sources ref ON ref.memory_id=m.id
 WHERE m.network=? AND m.room=? AND m.person='bot' AND m.at>=? AND m.at<=?`
	args := []any{s.Network, room, at.AddDate(0, 0, -90).UnixMilli(), at.UnixMilli()}
	if messageID != "" {
		query += " AND (m.msg=? OR m.parent=?)"
		args = append(args, messageID, messageID)
	}
	var answer AnswerSources
	var data string
	err := s.QueryRowContext(ctx, query+" ORDER BY m.at DESC,m.id DESC LIMIT 1", args...).Scan(&answer.MessageID, &answer.Text, &data)
	if err == nil {
		err = json.Unmarshal([]byte(data), &answer.URLs)
	}
	return answer, err
}
