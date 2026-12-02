package state

import "context"

// Return public nicknames only. Multiple exact identities may share a nick.
func (s *Store) IgnoredNicks(ctx context.Context, after string) ([]string, string, error) {
	const pageSize = 64
	rows, err := s.QueryContext(ctx, `SELECT DISTINCT substr(mask,1,instr(mask,'!')-1) AS nick FROM users
 WHERE network=? AND role='ignored' AND substr(mask,1,instr(mask,'!')-1)>? ORDER BY nick LIMIT ?`, s.Network, after, pageSize+1)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	names := []string{}
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, "", err
		}
		names = append(names, name)
	}
	if err = rows.Err(); err != nil {
		return nil, "", err
	}
	if len(names) > pageSize {
		return names[:pageSize], names[pageSize-1], nil
	}
	return names, "", nil
}
