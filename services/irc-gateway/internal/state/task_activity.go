package state

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"strings"
	"time"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
)

const taskMessageSchema = `
CREATE TABLE IF NOT EXISTS task_messages(
 request TEXT PRIMARY KEY REFERENCES billing_requests(id) ON DELETE CASCADE,
 memory_id INTEGER NOT NULL REFERENCES memory(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS rejected_mentions(
 request TEXT PRIMARY KEY, memory_id INTEGER NOT NULL REFERENCES memory(id) ON DELETE CASCADE, at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS billing_room_time ON billing_requests(network,channel COLLATE NOCASE,at);`

// Record only the identity of an already archived public mention. The memory
// foreign key applies archive deletion and room and person scope on lookup.
func (s *Store) RecordDeclinedMention(id, room, msg string, at time.Time) error {
	_, err := s.Exec(`INSERT INTO rejected_mentions(request,memory_id,at)
 VALUES (?,(SELECT id FROM memory WHERE network=? AND room=? AND msg=?),?)`, id, s.Network, room, msg, at.UnixMilli())
	return err
}

type TaskRef struct {
	ID      string    `json:"request_id"`
	At      time.Time `json:"asked_at"`
	Speaker string    `json:"speaker"`
}

// Each query, including an exact ID lookup, enforces the same visibility boundary.
// Topic and message searches only reference eligible, archived public messages.
func (s *Store) FindTasks(ctx context.Context, channel, room, mask, current, scope, ref, query string, now time.Time, limit, offset int) ([]TaskRef, error) {
	const base = `SELECT r.id,r.at,r.nick,r.rowid AS tie FROM billing_requests r
 LEFT JOIN task_messages t ON t.request=r.id LEFT JOIN memory m ON m.id=t.memory_id AND m.network=r.network AND m.room=?
 WHERE r.network=? AND r.channel=? COLLATE NOCASE AND r.id<>? AND r.at BETWEEN ? AND ?
 AND (r.person=? OR (?='channel' AND (m.id IS NOT NULL OR EXISTS(SELECT 1 FROM delivered_answers d WHERE d.request=r.id)
 OR EXISTS(SELECT 1 FROM events e WHERE e.request_id=r.id AND e.channel=r.channel COLLATE NOCASE AND e.name='ai.question' AND e.component='ai'))))`
	stmt := base
	args := []any{room, s.Network, channel, current, now.Add(-7 * 24 * time.Hour).UnixMilli(), now.UnixMilli(), s.MemoryPerson("billing", mask), scope}
	if ref != "" {
		stmt += ` AND (r.id=? OR m.msg=? OR EXISTS(SELECT 1 FROM memory b WHERE b.network=m.network AND b.room=m.room AND b.msg=? AND b.person='bot' AND b.parent=m.msg))`
		args = append(args, ref, ref, ref)
	}
	if query != "" {
		// Pre-index requests can match while their original public mention is
		// retained in the journal. Never search arbitrary diagnostic bodies.
		stmt += ` AND (instr(lower(m.body),lower(?))>0 OR (t.memory_id IS NULL AND EXISTS(
 SELECT 1 FROM events e JOIN memory old ON old.network=r.network AND old.room=?
 AND old.speaker=e.actor AND old.body=e.body AND old.at BETWEEN r.at-90000 AND r.at+90000
 WHERE e.request_id=r.id AND e.component='ai' AND e.name='ai.question' AND e.channel=r.channel COLLATE NOCASE
 AND instr(lower(old.body),lower(?))>0)))`
		args = append(args, query, room, query)
	}
	stmt += ` UNION ALL SELECT b.request,b.at,m.speaker,b.rowid FROM rejected_mentions b
 JOIN memory m ON m.id=b.memory_id WHERE m.network=? AND m.room=? AND b.request<>? AND b.at BETWEEN ? AND ?
 AND (?='channel' OR m.person=?)`
	args = append(args, s.Network, room, current, now.Add(-7*24*time.Hour).UnixMilli(), now.UnixMilli(), scope, s.MemoryPerson(room, mask))
	if ref != "" {
		stmt += " AND (b.request=? OR m.msg=?)"
		args = append(args, ref, ref)
	}
	if query != "" {
		stmt += " AND instr(lower(m.body),lower(?))>0"
		args = append(args, query)
	}
	rows, err := s.QueryContext(ctx, "SELECT id,at,nick FROM ("+stmt+") ORDER BY at DESC,tie DESC,id DESC LIMIT ? OFFSET ?", append(args, limit, offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tasks := []TaskRef{}
	for rows.Next() {
		var task TaskRef
		var at int64
		if err := rows.Scan(&task.ID, &at, &task.Speaker); err != nil {
			return nil, err
		}
		task.At = time.UnixMilli(at).UTC()
		tasks = append(tasks, task)
	}
	return tasks, rows.Err()
}

type TaskEvent struct {
	At          time.Time `json:"at"`
	Kind        string    `json:"event"`
	Tool        string    `json:"tool,omitempty"`
	Status      string    `json:"status,omitempty"`
	RoleScope   string    `json:"role_scope,omitempty"`
	OwnerTarget bool      `json:"owner_target,omitempty"`
	Operation   string    `json:"operation,omitempty"`
	Reason      string    `json:"reason,omitempty"`
}

type TaskGame struct {
	ViewerURL string `json:"viewer_url,omitempty"`
	Number    int64  `json:"number"`
	Stage     string `json:"stage"`
	Failure   string `json:"failure,omitempty"`
}

type TaskActivity struct {
	Game *TaskGame `json:"game,omitempty"`
	TaskRef
	ToolStarts    int            `json:"recorded_tool_starts"`
	Tools         map[string]int `json:"starts_by_tool"`
	ProviderCalls int            `json:"metered_openai_calls"`
	InputTokens   int64          `json:"recorded_input_tokens"`
	OutputTokens  int64          `json:"recorded_output_tokens"`
	Events        []TaskEvent    `json:"events"`
	Next          int            `json:"next_offset,omitempty"`
}

// summary is a legacy display string. Extract only a registered identifier.
func diagnosticTool(summary string) string {
	switch summary {
	case "Owner Bash finished", "Owner Bash did not run", "Lookup finished · owner host operation":
		return toolspec.HostBash.Name
	}
	name := strings.TrimSuffix(summary, " finished")
	for _, prefix := range []string{"Running ", "Looking up ", "Lookup finished · ", "Tool input rejected · ", "Scope check for "} {
		if s, ok := strings.CutPrefix(summary, prefix); ok {
			name = s
			break
		}
	}
	if d, ok := toolspec.Find(name); ok {
		return d.Name
	}
	return ""
}

// Outcomes can contain arbitrary upstream errors. Only reviewed machine codes
// may cross into a public reply. Unknown errors retain their event and time.
//
//go:embed public_outcomes.txt
var outcomeList string

var publicOutcomes = func() map[string]bool {
	codes := map[string]bool{}
	for _, code := range strings.Fields(outcomeList) {
		codes[code] = true
	}
	return codes
}()

func diagnosticStatus(code string) string {
	if code == "" || publicOutcomes[code] {
		return code
	}
	return "unclassified"
}

func (s *Store) TaskLog(ctx context.Context, task TaskRef, channel string, offset int, now time.Time) (TaskActivity, error) {
	out := TaskActivity{TaskRef: task, Tools: map[string]int{}, Events: []TaskEvent{}}
	// Scope was checked in FindTasks. Read a consistent view for counts and pages.
	tx, err := s.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, "SELECT count(*),coalesce(sum(input),0),coalesce(sum(output),0) FROM billing_calls WHERE request=? AND kind LIKE 'openai.%'", task.ID).Scan(&out.ProviderCalls, &out.InputTokens, &out.OutputTokens); err != nil {
		return out, err
	}
	// Jobs use the originating mention ID (or the request ID on older inputs).
	// Include only display fields in the same room and network.
	var game TaskGame
	var reason, viewer string
	var expires int64
	err = tx.QueryRowContext(ctx, `SELECT number,stage,reason,url,expires FROM game_jobs
		WHERE notified=1 AND network=? AND room=? COLLATE NOCASE AND (message_id=? OR message_id=(
		  SELECT m.msg FROM task_messages t JOIN memory m ON m.id=t.memory_id
		  WHERE t.request=? AND m.network=game_jobs.network AND m.room=game_jobs.room))`,
		s.Network, channel, task.ID, task.ID).Scan(&game.Number, &game.Stage, &reason, &viewer, &expires)
	if err == nil {
		if game.Stage == "done" && expires > now.UnixMilli() && v1.PageURL(viewer) {
			game.ViewerURL = viewer
		}
		if game.Stage == "failed" {
			game.Failure = v1.GameFailureText(reason)
		}
		out.Game = &game
	} else if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	const eventFilter = ` FROM events WHERE request_id=? AND request_id<>'' AND component='ai' AND channel=? COLLATE NOCASE AND ts BETWEEN ? AND ?`
	args := []any{task.ID, channel, now.Add(-7 * 24 * time.Hour).UnixMilli(), now.UnixMilli()}
	rows, err := tx.QueryContext(ctx, "SELECT coalesce(nullif(public_tool,''),summary),count(*)"+eventFilter+" AND name='ai.tool_start' GROUP BY coalesce(nullif(public_tool,''),summary)", args...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var label string
		var n int
		if err = rows.Scan(&label, &n); err != nil {
			rows.Close()
			return out, err
		}
		tool := diagnosticTool(label)
		if tool == "" {
			tool = "unclassified"
		}
		out.Tools[tool] += n
		out.ToolStarts += n
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return out, err
	}
	const events = ` AND name IN ('ai.trade','ai.question','ai.progress','ai.progress_skipped','ai.progress_usage','ai.reply_recipient','ai.queued','ai.generating','ai.model_selected','ai.agent_start','ai.agent_finish','ai.authorization','ai.tool_start','ai.tool_result','ai.published','ai.usage','ai.failure','ai.cancelled','ai.expired','ai.skipped','ai.busy','ai.reply','ai.echo') ORDER BY id LIMIT 25 OFFSET ?`
	rows, err = tx.QueryContext(ctx, `SELECT ts,name,summary,outcome,public_tool,CASE WHEN name IN ('ai.authorization','ai.tool_start') OR (name='ai.tool_result' AND summary='Tool request declined') THEN detail ELSE '' END`+eventFilter+events, append(args, offset)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(out.Events) == 24 {
			out.Next = offset + 24
			break
		}
		var e TaskEvent
		var at int64
		var label, outcome, tool, reason string
		if err = rows.Scan(&at, &e.Kind, &label, &outcome, &tool, &reason); err != nil {
			return out, err
		}
		e.At, e.Kind, e.Status = time.UnixMilli(at).UTC(), strings.TrimPrefix(e.Kind, "ai."), diagnosticStatus(outcome)
		switch e.Kind {
		case "tool_start", "tool_result", "authorization", "trade", "published":
			if d, ok := toolspec.Find(tool); ok {
				e.Tool = d.Name
			} else if label == "Tool request declined" {
				if d, ok := toolspec.Find(reason); ok {
					e.Tool = d.Name
				}
			} else {
				e.Tool = diagnosticTool(label)
			}
		}
		if e.Kind == "tool_start" && e.Tool == toolspec.RoleChange.Name {
			_, scope, _ := strings.Cut(reason, " role_scope=")
			switch scope {
			case "channel", "only_channel", "network":
				e.RoleScope = scope
			}
		}
		if e.Kind == "tool_start" && toolspec.UserTarget(e.Tool) {
			e.OwnerTarget = strings.HasSuffix(reason, " owner_target=true")
		}
		if e.Kind == "tool_start" && (toolspec.UserTarget(e.Tool) || e.Tool == toolspec.Files.Name || e.Tool == toolspec.ChannelRules.Name || e.Tool == toolspec.FeedWatches.Name || e.Tool == toolspec.MarketData.Name) {
			_, op, _ := strings.Cut(reason, " operation=")
			op, _, _ = strings.Cut(op, " ")
			spec, _ := toolspec.Find(e.Tool)
			for _, allowed := range spec.Operations {
				if op == allowed.Name {
					e.Operation = op
					break
				}
			}
		}
		if e.Kind == "authorization" && v1.ValidActionScopeReason(reason) {
			e.Reason = reason
		}
		out.Events = append(out.Events, e)
	}
	return out, rows.Err()
}
