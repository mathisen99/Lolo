package state

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPublicDailyCeilingAndMediaReservations(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir, "net", "test", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	const owner = "boss!id@home"
	if _, err = db.Exec("INSERT INTO users VALUES(?,?,'owner')", db.Network, owner); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 23, 59, 59, 0, time.UTC)
	admit := func(id, mask string, at time.Time) error {
		return db.BillChannelMention(id, mask, "#first", at, "#first", "", 3)
	}
	if err := db.BillRequest("background", "feed!b@local", "", now); err != nil {
		t.Fatal(err)
	}
	if err := admit("own", owner, now); err != nil {
		t.Fatal(err)
	}
	var seen atomic.Int32
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := admit(fmt.Sprint(i), fmt.Sprintf("reader%d!i@host%d", i, i), now)
			if err == nil {
				seen.Add(1)
			} else if err != ErrDailyRequestLimit {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if seen.Load() != 3 {
		t.Fatal(seen.Load())
	}
	for i := range 3 {
		mask := fmt.Sprintf("reader%d!ident%d@host", i, i)
		id := fmt.Sprint(i)
		if got, err := db.ReserveImage(mask, id, "img", now); err != nil || got != "ok" {
			t.Fatal(got, err)
		}
		if got, err := db.ReserveSong(mask, id, now); err != nil || got != "ok" {
			t.Fatal(got, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(dir, "net", "again", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	const other = "other!user@host"
	if err := admit("blocked", other, now); err != ErrDailyRequestLimit {
		t.Fatal(err)
	}
	if err := admit("owner-again", owner, now); err != nil {
		t.Fatal(err)
	}
	if err := admit("next", other, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if got, err := db.ReserveImage(other, "next", "img", now); err != nil || got != "image_limit_3_per_12h" {
		t.Fatal(got, err)
	}
	if got, err := db.ReserveSong(other, "next", now); err != nil || got != "song_limit_3_per_12h" {
		t.Fatal(got, err)
	}
	if got, err := db.ReserveSong("reader1!ident1@host", "1", now); err != nil || got != "ok" {
		t.Fatal("revision", got, err)
	}
	if got, err := db.ReserveSong("other!user@other", "different", now); err != nil || got != "ok" {
		t.Fatal(got, err)
	}
	if got, err := db.ReserveSong(other, "expired", now.Add(12*time.Hour)); err != nil || got != "ok" {
		t.Fatal(got, err)
	}
}
