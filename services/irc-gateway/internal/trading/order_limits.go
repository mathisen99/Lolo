package trading

import (
	"database/sql"
	"errors"
	"time"

	v1 "lolo.local/contracts/v1"
)

const (
	ordersPerMinute  = 5
	activeOrderLimit = 10
)

// Check inside the transaction that reserves the stake. Closed or cancelled
// orders still count towards the placement rate. The account follows the player
// across weekly resets.
func checkOrderLimits(tx *sql.Tx, account int64, now time.Time) (v1.ToolResult, error) {
	var full bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM paper_orders WHERE account=? AND active=1 LIMIT 1 OFFSET ?)", account, activeOrderLimit-1).Scan(&full); err != nil {
		return v1.ToolResult{}, err
	}
	if full {
		return v1.ToolResult{Status: "game_active_order_limit", Data: map[string]int{"max_open_or_pending": activeOrderLimit}}, nil
	}
	// Accepted is always UTC. Removing the trailing Z orders RFC3339Nano's
	// optional fractional seconds correctly, including exact-second entries.
	var oldest string
	err := tx.QueryRow(`SELECT json_extract(detail,'$.Accepted') FROM paper_orders WHERE account=?
		ORDER BY rtrim(json_extract(detail,'$.Accepted'),'Z') DESC LIMIT 1 OFFSET ?`, account, ordersPerMinute-1).Scan(&oldest)
	if errors.Is(err, sql.ErrNoRows) {
		return v1.ToolResult{}, nil
	}
	if err != nil {
		return v1.ToolResult{}, err
	}
	accepted, err := time.Parse(time.RFC3339Nano, oldest)
	if err != nil {
		return v1.ToolResult{}, err
	}
	if retry := accepted.Add(time.Minute); now.Before(retry) {
		return v1.ToolResult{Status: "game_order_rate_limit", Data: map[string]any{"max_orders_per_minute": ordersPerMinute, "retry_at": retry.UTC()}}, nil
	}
	return v1.ToolResult{}, nil
}
