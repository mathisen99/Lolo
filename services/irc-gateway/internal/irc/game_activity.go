package irc

import (
	"time"

	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func (g *Gateway) recordGameActivity(task state.GameTask, activity v1.GameActivity) error {
	if len(activity.Text) > v1.MaxGameActivityText {
		return nil
	}
	text := g.Trace.ChatText(activity.Text)
	var summary string
	switch activity.Kind {
	case "started":
		summary = "Codex started its turn"
	case "message":
		if text == "" {
			return nil
		}
		summary = "Codex update"
	case "command_started":
		summary = "Codex is running a command"
	case "command_finished":
		summary = "Codex command completed"
	case "command_failed":
		summary = "Codex command failed"
	case "files_changed":
		summary = "Codex changed game files"
	case "finished":
		summary = "Codex finished its turn"
	case "repair":
		summary = "Codex is repairing a validation issue"
	case "limit":
		summary = "Codex activity limit reached. Build stages will still update."
	default:
		return nil
	}
	return g.DB.RecordGameActivity(task, time.Now(), summary, text)
}
