package irc

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func (s *session) createGame(j toolJob, brief, soundtrack string) v1.ToolResult {
	q := j.q
	brief = strings.TrimSpace(brief)
	if brief == "" || s.g.Trace.ChatText(brief) != brief || !slices.Contains(toolspec.CreateGame.Choices["soundtrack"], soundtrack) {
		return v1.ToolResult{Status: "invalid_game_arguments"}
	}
	message := q.request.Ask.MessageID
	if message == "" {
		message = q.request.ID
	}
	number, err := s.g.DB.QueueGame(j.ctx, q.key, q.mask, q.nick, message, brief, soundtrack == "suno", time.Now(), j.call.GameImages...)
	if errors.Is(err, state.ErrGameQueueFull) {
		return v1.ToolResult{Status: "game_queue_full"}
	}
	if err != nil {
		return actionError(err)
	}
	q.gameNumber = number
	return v1.ToolResult{Status: "ok", Count: 1, Data: map[string]any{
		"number": number, "reference": fmt.Sprintf("#%d", number), "stage": "queued",
	}}
}

func (s *session) gameTask(j toolJob, requested string) v1.ToolResult {
	q := j.q
	var number int64
	if value := strings.TrimSpace(requested); value != "" {
		var err error
		number, err = strconv.ParseInt(strings.TrimPrefix(value, "#"), 10, 64)
		if err != nil || number <= 0 {
			return v1.ToolResult{Status: "invalid_task_number"}
		}
	}
	task, err := s.g.DB.GameStatus(j.ctx, number, q.key, j.subject().mask)
	if errors.Is(err, sql.ErrNoRows) {
		return v1.ToolResult{Status: "game_task_not_found"}
	}
	if err != nil {
		return actionError(err)
	}
	data := map[string]any{"number": task.Number, "stage": task.Stage}
	switch task.Stage {
	case "done":
		if task.Expires <= time.Now().UnixMilli() {
			data["stage"] = "expired"
		} else if v1.PageURL(task.URL) {
			data["viewer_url"] = task.URL
			data["expires_at"] = time.UnixMilli(task.Expires).UTC()
			if !slices.Contains(q.artifactURLs, task.URL) {
				q.artifactURLs = append(q.artifactURLs, task.URL)
			}
			if task.Reason != "" {
				data["audio_fallback"] = task.Reason
			}
		}
	case "failed", "interrupted":
		if task.Reason == "restart" {
			data["failure"] = "The service restarted during the build."
		} else {
			data["failure"] = v1.GameFailureText(task.Reason)
		}
	}
	return v1.ToolResult{Status: "ok", Count: 1, Data: data}
}
