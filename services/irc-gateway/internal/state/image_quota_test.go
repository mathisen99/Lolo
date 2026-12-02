package state

import (
	"fmt"
	"lolo.local/contracts/toolspec"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestImageWindow(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, "libera", "first", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	var wg sync.WaitGroup
	var allowed atomic.Int32
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status, e := s.ReserveImage("reader!id@cloak", "q", fmt.Sprint(i), now)
			if e != nil {
				t.Error(e)
			}
			if status == "ok" {
				allowed.Add(1)
			} else if status != "image_limit_3_per_12h" {
				t.Error(status)
			}
		}()
	}
	wg.Wait()
	if allowed.Load() != 3 {
		t.Fatal(allowed.Load())
	}
	s.Close()
	s, err = Open(dir, "libera", "next", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	test := func(mask, request string, at time.Time, want string) {
		t.Helper()
		got, err := s.ReserveImage(mask, request, "call", at)
		if err != nil || got != want {
			t.Fatal(got, err)
		}
	}
	test("reader!id@cloak", "other-channel", now.Add(12*time.Hour-time.Millisecond), "image_limit_3_per_12h")
	test("reader!id@other", "different-mask", now, "ok")
	test("reader!id@cloak", "expired", now.Add(12*time.Hour), "ok")
	if _, err = s.Exec("INSERT INTO users VALUES('libera','o!i@h','owner'),('libera','a!i@h','admin')"); err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"o!i@h", "a!i@h"} {
		for i := range 5 {
			test(m, fmt.Sprint(i), now, "ok")
		}
	}
	if err = s.SetToolRule(Actor{Mask: "o!i@h"}, "run_python.network", "normal"); err != ErrInvalidRule {
		t.Fatal(err)
	}
	p := toolspec.Policy{"run_python.network": "normal"}
	for _, r := range []string{"normal", "admin", "ignored"} {
		if p.Grants(r).Has("run_python", "network") {
			t.Fatal(r)
		}
	}
}
