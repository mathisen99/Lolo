package games

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	v1 "lolo.local/contracts/v1"
)

// Codex writes JSONL in arbitrary chunks. Keep a bounded record buffer and
// resume at the next newline if a tool result makes a record too large.
type authorOutput struct {
	line      []byte
	oversized bool
	completed bool
	report    func(v1.GameActivity) error
}

func (o *authorOutput) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		end := bytes.IndexByte(p, '\n')
		if end < 0 {
			o.append(p)
			break
		}
		o.append(p[:end])
		if !o.oversized {
			if err := o.event(); err != nil {
				return n - len(p) + end + 1, err
			}
		}
		o.line, o.oversized = o.line[:0], false
		p = p[end+1:]
	}
	return n, nil
}

func (o *authorOutput) append(data []byte) {
	if o.oversized || len(o.line)+len(data) > 64<<10 {
		o.oversized = true
		return
	}
	o.line = append(o.line, data...)
}

func (o *authorOutput) event() error {
	var event struct {
		Type string `json:"type"`
		Item struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Status   string `json:"status"`
			ExitCode *int   `json:"exit_code"`
			Changes  []struct {
				Path string `json:"path"`
			} `json:"changes"`
		} `json:"item"`
	}
	if json.Unmarshal(o.line, &event) != nil {
		return nil
	}
	if event.Type == "turn.completed" {
		o.completed = true
	}
	if o.report == nil {
		return nil
	}
	item := event.Item
	var activity v1.GameActivity
	switch {
	case event.Type == "turn.started":
		activity.Kind = "started"
	case event.Type == "item.completed" && item.Type == "agent_message":
		activity.Kind, activity.Text = "message", activityText(item.Text)
		if activity.Text == "" {
			return nil
		}
	case event.Type == "item.started" && item.Type == "command_execution":
		activity.Kind = "command_started"
	case event.Type == "item.completed" && item.Type == "command_execution":
		activity.Kind = "command_finished"
		if item.Status == "failed" || item.ExitCode != nil && *item.ExitCode != 0 {
			activity.Kind = "command_failed"
			if item.ExitCode != nil {
				activity.Text = "Exit status " + strconv.Itoa(*item.ExitCode)
			}
		}
	case event.Type == "item.completed" && item.Type == "file_change":
		activity.Kind = "files_changed"
		var files []string
		for _, change := range item.Changes {
			switch name := filepath.Base(change.Path); name {
			case "body.html", "style.css", "game.js", "game.json", "score.scrim":
				files = append(files, name)
			}
		}
		activity.Text = activityText(strings.Join(files, ", "))
	case event.Type == "turn.completed":
		activity.Kind = "finished"
	default:
		return nil
	}
	return o.report(activity)
}

func activityText(raw string) string {
	text := strings.Join(strings.FieldsFunc(raw, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.In(r, unicode.Cf)
	}), " ")
	const limit = v1.MaxGameActivityText - len("…")
	if len(text) > v1.MaxGameActivityText {
		end := limit
		for !utf8.RuneStart(text[end]) {
			end--
		}
		text = text[:end] + "…"
	}
	return text
}
