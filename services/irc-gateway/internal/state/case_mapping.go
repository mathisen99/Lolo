package state

import "database/sql"

const caseMappingSchema = "CREATE TABLE IF NOT EXISTS network_casemapping(network TEXT PRIMARY KEY, mapping TEXT NOT NULL);"

// Local owner maintenance uses the same nickname comparison as the live server.
func (s *Store) SetCaseMapping(mapping string) error {
	_, err := s.Exec("INSERT INTO network_casemapping VALUES(?,?) ON CONFLICT(network) DO UPDATE SET mapping=excluded.mapping WHERE network_casemapping.mapping<>excluded.mapping", s.Network, mapping)
	return err
}
func (s *Store) CaseMapping() (string, error) {
	var mapping string
	err := s.QueryRow("SELECT mapping FROM network_casemapping WHERE network=?", s.Network).Scan(&mapping)
	if err == sql.ErrNoRows {
		return "rfc1459", nil
	}
	return mapping, err
}
