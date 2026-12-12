package irc

import (
	"database/sql"
	"errors"

	v1 "lolo.local/contracts/v1"
)

func (s *session) answerSources(j toolJob, id string) v1.ToolResult {
	q := j.q
	if id == "" {
		id = q.request.Ask.ReplyTo
	}
	answer, err := s.g.DB.SourcesForAnswer(j.ctx, q.key, id, q.started)
	if errors.Is(err, sql.ErrNoRows) {
		return v1.ToolResult{Status: "answer_not_found"}
	}
	if err != nil {
		return v1.ToolResult{Status: "unavailable"}
	}
	links := observedBotbinLinks(answer.Text)
	q.knownLinks = append(q.knownLinks, links...)
	return v1.ToolResult{Status: "ok", Count: len(answer.URLs), SourceURLs: answer.URLs, ResourceURLs: links,
		Data: map[string]string{"message_id": answer.MessageID, "answer_excerpt": answer.Text}}
}
