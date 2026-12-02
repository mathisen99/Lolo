package state

func (s *Store) Channels() ([]string, error) {
	rows, err := s.Query("SELECT name FROM channels WHERE network=? AND suspended=0 ORDER BY key", s.Network)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var ch string
		if err = rows.Scan(&ch); err != nil {
			return nil, err
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}
func (s *Store) SetChannel(key, name string, join bool) error {
	if join {
		_, err := s.Exec("INSERT INTO channels VALUES(?,?,?,0) ON CONFLICT(network,key) DO UPDATE SET name=excluded.name,suspended=0", s.Network, key, name)
		return err
	}
	_, err := s.Exec("DELETE FROM channels WHERE network=? AND key=?", s.Network, key)
	return err
}
func (s *Store) Suspend(key string) error {
	_, err := s.Exec("UPDATE channels SET suspended=1 WHERE network=? AND key=?", s.Network, key)
	return err
}
