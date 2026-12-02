package state

import "time"

// MarketHistory visits the pinned sender's retained closes and today's bulletins,
// newest first. Today's records and server message IDs also suppress replay.
func (s *Store) MarketHistory(person, serverID, session string, day, at time.Time, visit func(time.Time, string) bool) (bool, error) {
	const room = "#robots"
	if serverID != "" {
		var exists bool
		err := s.QueryRow("SELECT EXISTS(SELECT 1 FROM memory WHERE network=? AND room=? AND person=? AND server_id=?)", s.Network, room, person, serverID).Scan(&exists)
		if err != nil || exists {
			return exists, err
		}
	}
	rows, err := s.Query(`SELECT at,body FROM memory WHERE network=? AND room=? AND person=? AND at>=? AND at<? AND (body LIKE 'market close:%' OR (at>=? AND body LIKE ?))
	ORDER BY at DESC,id DESC`, s.Network, room, person, at.AddDate(0, 0, -90).UnixMilli(), day.AddDate(0, 0, 1).UnixMilli(), day.UnixMilli(), session+":%")
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var stamp int64
		var text string
		if err := rows.Scan(&stamp, &text); err != nil {
			return false, err
		}
		if !visit(time.UnixMilli(stamp), text) {
			break
		}
	}
	return false, rows.Err()
}
