package state

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	v1 "lolo.local/contracts/v1"
)

var ErrGameQueueFull = errors.New("game queue full")

// The table is additive so an older gateway can still open the database.
const gameJobSchema = `
CREATE TABLE IF NOT EXISTS game_jobs(
 number INTEGER PRIMARY KEY AUTOINCREMENT, network TEXT NOT NULL, job TEXT NOT NULL UNIQUE,
 room TEXT NOT NULL, owner TEXT NOT NULL, nick TEXT NOT NULL, message_id TEXT NOT NULL,
 brief TEXT NOT NULL, suno BOOL NOT NULL, stage TEXT NOT NULL DEFAULT 'queued',
 url TEXT NOT NULL DEFAULT '', reason TEXT NOT NULL DEFAULT '', expires INTEGER NOT NULL DEFAULT 0,
 updated INTEGER NOT NULL, notified BOOL NOT NULL DEFAULT 0,
 UNIQUE(network, room, message_id)
);
CREATE TABLE IF NOT EXISTS game_images(job TEXT PRIMARY KEY, payload BLOB NOT NULL);
CREATE TRIGGER IF NOT EXISTS game_images_finished AFTER UPDATE OF stage ON game_jobs
WHEN NEW.stage IN ('done','interrupted','failed') BEGIN DELETE FROM game_images WHERE job=NEW.job; END;
CREATE INDEX IF NOT EXISTS game_jobs_queue ON game_jobs(network, stage, number);
`

type GameTask struct {
	v1.GameJob
	Number                                int64
	Room, Owner, Nick, Stage, URL, Reason string
	Updated, Expires                      int64
}

func (s *Store) QueueGame(ctx context.Context, room, owner, nick, message, brief string, suno bool, now time.Time, images ...[]byte) (int64, error) {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	r, err := role(tx, s.Network, owner)
	if err != nil {
		return 0, err
	}
	if r != "owner" {
		return 0, ErrDenied
	}
	var number int64
	err = tx.QueryRowContext(ctx, "SELECT number FROM game_jobs WHERE network=? AND room=? AND message_id=? AND owner=?", s.Network, room, message, owner).Scan(&number)
	if !errors.Is(err, sql.ErrNoRows) {
		return number, err
	}
	var waiting int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM game_jobs WHERE network=? AND stage='queued'", s.Network).Scan(&waiting); err != nil {
		return 0, err
	}
	if waiting >= 4 {
		return 0, ErrGameQueueFull
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO game_jobs(network,job,room,owner,nick,message_id,brief,suno,updated)
		VALUES(?,?,?,?,?,?,?,?,?) RETURNING number`, s.Network, rand.Text(), room, owner, nick, message, brief, suno, now.UnixMilli()).Scan(&number)
	if err != nil {
		return 0, err
	}
	if len(images) > 0 {
		if !v1.ValidGameImages(images) {
			return 0, errors.New("invalid game images")
		}
		payload, err := json.Marshal(images)
		if err != nil {
			return 0, err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO game_images(job,payload) SELECT job,? FROM game_jobs WHERE number=?", payload, number); err != nil {
			return 0, err
		}
	}
	if err := s.insertGameStage(tx, GameTask{Number: number, Room: room, Nick: nick}, "queued", "", "", now); err != nil {
		return 0, err
	}
	return number, tx.Commit()
}

const gameColumns = "number,job,room,owner,nick,brief,suno,stage,url,reason,expires,updated"

type scanner interface{ Scan(...any) error }

func readGameTask(row scanner) (g GameTask, err error) {
	err = row.Scan(&g.Number, &g.ID, &g.Room, &g.Owner, &g.Nick, &g.Brief, &g.Suno, &g.Stage, &g.URL, &g.Reason, &g.Expires, &g.Updated)
	return
}

func (s *Store) GameStatus(ctx context.Context, number int64, room, owner string) (GameTask, error) {
	query := "SELECT " + gameColumns + " FROM game_jobs WHERE network=? AND room=? AND owner=?"
	if number == 0 {
		return readGameTask(s.QueryRowContext(ctx, query+" ORDER BY number DESC LIMIT 1", s.Network, room, owner))
	}
	return readGameTask(s.QueryRowContext(ctx, query+" AND number=?", s.Network, room, owner, number))
}

func (s *Store) ClaimGame(ctx context.Context, now time.Time) (GameTask, error) {
	task, err := readGameTask(s.QueryRowContext(ctx, `UPDATE game_jobs SET stage='claimed',updated=?
		WHERE number=(SELECT number FROM game_jobs WHERE network=? AND stage='queued' ORDER BY number LIMIT 1)
		RETURNING `+gameColumns, now.UnixMilli(), s.Network))
	if err != nil {
		return task, err
	}
	var raw []byte
	err = s.QueryRowContext(ctx, "SELECT payload FROM game_images WHERE job=?", task.ID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	} else if err == nil {
		err = json.Unmarshal(raw, &task.Images)
	}
	if err != nil {
		return task, errors.Join(err, s.GameStage(ctx, task.ID, "queued", now))
	}
	return task, nil
}

func (s *Store) GameStage(ctx context.Context, id, stage string, now time.Time) error {
	query := `UPDATE game_jobs SET stage=?,updated=? WHERE network=? AND job=?
		AND stage NOT IN ('done','failed','interrupted')`
	args := []any{stage, now.UnixMilli(), s.Network, id}
	if stage == "queued" {
		// A busy worker leaves the task waiting in the same queue.
		_, err := s.ExecContext(ctx, query, args...)
		return err
	}
	return s.changeGameWithEvent(ctx, query, args, stage, "", "", now)
}

func (s *Store) FinishGame(ctx context.Context, update v1.GameUpdate, now time.Time) error {
	var expires int64
	var link string
	if update.Published() {
		expires = update.ExpiresAt.UnixMilli()
		link = update.URL
	}
	query := `UPDATE game_jobs SET stage=?,url=?,reason=?,expires=?,brief='',updated=?
		WHERE network=? AND job=? AND stage NOT IN ('done','failed','interrupted')`
	args := []any{update.Stage, update.URL, update.Reason, expires, now.UnixMilli(), s.Network, update.ID}
	return s.changeGameWithEvent(ctx, query, args, update.Stage, update.Reason, link, now)
}

func (s *Store) changeGameWithEvent(ctx context.Context, query string, args []any, stage, reason, link string, now time.Time) error {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, query+gameEventColumns, args...)
	if err != nil {
		return err
	}
	if err := s.recordGameStage(tx, rows, stage, reason, link, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) RecoverGames(ctx context.Context, now time.Time) error {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, "UPDATE game_jobs SET stage='recovering', updated=? WHERE network=? AND stage='publishing'"+gameEventColumns, now.UnixMilli(), s.Network)
	if err != nil {
		return err
	}
	if err := s.recordGameStage(tx, rows, "recovering", "", "", now); err != nil {
		return err
	}
	rows, err = tx.QueryContext(ctx, `UPDATE game_jobs SET stage='interrupted',brief='',reason='restart',updated=?
		WHERE network=? AND stage IN ('claimed','building','testing','audio')`+gameEventColumns, now.UnixMilli(), s.Network)
	if err != nil {
		return err
	}
	if err := s.recordGameStage(tx, rows, "interrupted", "restart", "", now); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GameForRecovery(ctx context.Context) (GameTask, error) {
	return readGameTask(s.QueryRowContext(ctx, "SELECT "+gameColumns+" FROM game_jobs WHERE network=? AND stage='recovering' AND updated<=? ORDER BY updated,number LIMIT 1", s.Network, time.Now().UnixMilli()))
}

// After an inconclusive receipt check, use updated as the next eligible check.
// Keeping the stage recoverable preserves the original publication ID.
func (s *Store) DeferGameRecovery(ctx context.Context, id string, after time.Time) error {
	_, err := s.ExecContext(ctx, "UPDATE game_jobs SET updated=? WHERE network=? AND job=? AND stage='recovering'", after.UnixMilli(), s.Network, id)
	return err
}

func (s *Store) PendingGameNotices(ctx context.Context) ([]GameTask, error) {
	rows, err := s.QueryContext(ctx, `SELECT `+gameColumns+` FROM game_jobs WHERE network=? AND notified=0
		AND stage IN ('done','failed','interrupted') ORDER BY number`, s.Network)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GameTask
	for rows.Next() {
		task, err := readGameTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, task)
	}
	return out, rows.Err()
}

func (s *Store) GameNotified(id int64) error {
	_, err := s.Exec("UPDATE game_jobs SET notified=1 WHERE network=? AND number=?", s.Network, id)
	return err
}
