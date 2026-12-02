package state

import (
	"database/sql"
	"lolo.local/contracts/toolspec"
	"path/filepath"
	"testing"
)

func TestUpgradePreservesOwnerAndToolRules(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, "libera", "test", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Exec("INSERT INTO users VALUES(?,?, 'owner'),(?,?, 'admin')", "libera", "owner!i@h", "libera", "admin!i@h"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Exec("DROP TABLE tool_policy; PRAGMA user_version=3"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(dir, "libera", "test", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	role, err := s.Role("admin!i@h")
	if err != nil || role != "admin" {
		t.Fatal(role, err)
	}
	if err = s.SetToolRule(Actor{Mask: "owner!i@h"}, "create_paste.overflow", "owner"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(dir, "libera", "test2", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p, err := s.ToolPolicy()
	if err != nil || p.Level("create_paste.overflow") != toolspec.OwnerOnly || !p.Allows("normal", "create_paste", "requested") {
		t.Fatal(p, err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "lolo.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var ver int
	if err = db.QueryRow("PRAGMA user_version").Scan(&ver); err != nil || ver != SchemaVersion {
		t.Fatal(ver, err)
	}
}
