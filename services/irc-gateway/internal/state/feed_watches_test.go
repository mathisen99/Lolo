package state

import (
	"testing"
	"time"

	v1 "lolo.local/contracts/v1"
)

func TestFeedAttemptMigrationAndRestart(t *testing.T) {
	dir := t.TempDir()
	open := func() *Store {
		t.Helper()
		s, err := Open(dir, "network", "run", "#room")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	db := open()
	ctx := t.Context()
	now := time.Now()
	for _, source := range []string{"x:id:123", "x:id:456"} {
		if _, err := db.SaveFeedWatch(ctx, FeedWatch{Source: source, Room: "#room", Cutoff: 1}, v1.FeedSnapshot{AccountSource: source}, false, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`ALTER TABLE feed_sources DROP COLUMN attempted;
		UPDATE feed_sources SET failures=1,error='feed_unavailable' WHERE source='x:id:456'`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db = open()
	ws, err := db.FeedWatches(ctx, "", 0)
	if err != nil || len(ws) != 2 || ws[0].LastAttempt != now.UnixMilli() || ws[1].LastAttempt != 0 || ws[1].Checked != now.UnixMilli() || ws[1].Failures != 1 {
		t.Fatal(ws, err)
	}
	at := now.Add(time.Hour)
	next := at.Add(10 * time.Minute)
	if err := db.FeedFailed("x:id:456", "feed_unavailable", at, next); err != nil {
		t.Fatal(err)
	}
	db.Close()
	ws, err = open().FeedWatches(ctx, "x:id:456", 0)
	if err != nil || len(ws) != 1 || ws[0].LastAttempt != at.UnixMilli() || ws[0].Checked != now.UnixMilli() || ws[0].NextCheck != next.UnixMilli() || ws[0].Failures != 2 {
		t.Fatal(ws, err)
	}
}
