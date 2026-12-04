package state

import (
	"database/sql"
	"errors"
	"strconv"
	"time"
)

func gameEvent(t GameTask, now time.Time, e Event) Event {
	e.Time, e.Component = now.UnixMilli(), "games"
	e.RequestID = "game-" + strconv.FormatInt(t.Number, 10)
	e.Actor, e.Channel = t.Nick, t.Room
	return e
}

func (s *Store) RecordGameActivity(t GameTask, now time.Time, summary, text string) error {
	e := gameEvent(t, now, Event{
		Run: s.Run, Name: "game.codex", Level: "INFO", Summary: summary, Body: text,
	})
	return insert(s, e)
}

// Each authoring pass emits game.building, including repairs after detailed
// Codex activity has reached its display limit.
func (s *Store) GameHadAnotherBuildPass(task GameTask) (bool, error) {
	var retried bool
	err := s.QueryRow(`SELECT EXISTS(SELECT 1 FROM events WHERE component='games'
		AND request_id=? AND channel=? AND name='game.building' LIMIT 1 OFFSET 1)`,
		"game-"+strconv.FormatInt(task.Number, 10), task.Room).Scan(&retried)
	return retried, err
}

func (s *Store) recordGameStage(tx *sql.Tx, rows *sql.Rows, stage, reason, link string, now time.Time) error {
	tasks := []GameTask{}
	for rows.Next() {
		var task GameTask
		if err := rows.Scan(&task.Number, &task.Room, &task.Nick); err != nil {
			rows.Close()
			return err
		}
		tasks = append(tasks, task)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, task := range tasks {
		if err := s.insertGameStage(tx, task, stage, reason, link, now); err != nil {
			return err
		}
	}
	return nil
}

const gameEventColumns = " RETURNING number,room,nick"

func (s *Store) insertGameStage(tx *sql.Tx, task GameTask, stage, reason, link string, now time.Time) error {
	e := gameEvent(task, now, Event{
		Run: s.Run, Name: "game." + stage, Level: "INFO", Outcome: reason, Body: link,
	})
	switch stage {
	case "queued":
		e.Summary = "Queued game task #" + strconv.FormatInt(task.Number, 10)
	case "building":
		e.Summary = "Building with Codex"
	case "testing":
		e.Summary = "Testing in Chrome"
	case "audio":
		e.Summary = "Preparing game audio"
	case "publishing":
		e.Summary = "Publishing to Botbin"
	case "recovering":
		e.Summary, e.Level = "Checking Botbin for a publication receipt", "WARN"
	case "done":
		e.Summary = "Game ready"
	case "failed":
		e.Summary, e.Level = "Game build failed", "ERROR"
	case "interrupted":
		e.Summary, e.Level = "Game build interrupted", "WARN"
	default:
		return errors.New("invalid game event stage")
	}
	return insert(tx, e)
}
