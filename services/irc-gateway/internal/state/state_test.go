package state

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestClaimRolesAndRecovery(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir, "libera", "test", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.PrepareClaim(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(db.ClaimFile())
	if err != nil {
		t.Fatal(err)
	}
	pass := strings.TrimSpace(string(b))
	if pass == "" {
		t.Fatal("empty pass")
	}
	a := Actor{Mask: "a!~i@home"}
	other := Actor{Mask: "b!~i@home"}
	done := make(chan error, 2)
	for _, actor := range []Actor{a, other} {
		go func() { done <- db.Claim(actor, pass) }()
	}
	wins := 0
	for range 2 {
		err := <-done
		if err == nil {
			wins++
		} else if !errors.Is(err, ErrDenied) {
			t.Fatal(err)
		}
	}
	if wins != 1 {
		t.Fatal(wins)
	}
	if r, _ := db.Role(a.Mask); r != "owner" {
		a, other = other, a
	}
	if err = db.SetRole(a, other.Mask, "admin"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		actor        Actor
		target, role string
		allow        bool
	}{
		{other, "new!i@h", "ignored", true}, {other, "new!i@h", "normal", true}, {other, "new!i@h", "delete", true}, {other, other.Mask, "delete", false}, {other, "new!i@h", "admin", false}, {other, a.Mask, "ignored", false}, {a, a.Mask, "delete", false}, {Actor{Mask: "a!~i@different"}, "new!i@h", "admin", false},
	} {
		err := db.SetRole(tc.actor, tc.target, tc.role)
		if (err == nil) != tc.allow {
			t.Errorf("%+v: %v", tc, err)
		}
	}
	if err = db.Observe("new!i@h"); err != nil {
		t.Fatal(err)
	}
	if r, _ := db.Role("new!i@h"); r != "normal" {
		t.Fatal(r)
	}
	if err = db.Rebind("fresh!i@cloak"); err != nil {
		t.Fatal(err)
	}
	if r, _ := db.Role(a.Mask); r != "normal" {
		t.Fatal(r)
	}
	if err = db.PrepareClaim(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(db.ClaimFile()); !os.IsNotExist(err) {
		t.Fatal("claim reissued")
	}
}
func TestPersistenceAndRetention(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, "libera", "one", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.BeginRun(); err != nil {
		t.Fatal(err)
	}
	if err = s.SetChannel("#test-room", "#test-room", false); err != nil {
		t.Fatal(err)
	}
	if err = s.SetChannel("#else", "#else", true); err != nil {
		t.Fatal(err)
	}
	if err = s.Suspend("#else"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, age := range []time.Duration{8 * 24 * time.Hour, 25 * time.Hour, time.Hour} {
		if err := insert(s, Event{Time: now.Add(-age).UnixMilli(), Body: "sample"}); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	s, err = Open(dir, "libera", "two", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.BeginRun(); err != nil {
		t.Fatal(err)
	}
	var phase string
	if err = s.QueryRow("SELECT phase FROM runs WHERE id='one'").Scan(&phase); err != nil || phase != "interrupted" {
		t.Fatal(phase, err)
	}
	if ch, err := s.Channels(); err != nil || len(ch) != 0 {
		t.Fatal(ch, err)
	}
	if err = s.Prune(now); err != nil {
		t.Fatal(err)
	}
	var events, bodies int
	if err = s.QueryRow("SELECT count(*),count(body) FROM events").Scan(&events, &bodies); err != nil || events != 2 || bodies != 1 {
		t.Fatal(events, bodies, err)
	}
}
