package state

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestFeedbackMigrationPaginationAndPreferenceBudget(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, "libera", "one", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Exec("DROP TABLE reports; DROP TABLE reply_preferences; PRAGMA user_version=6"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(dir, "libera", "two", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	const mask = "ann!user@host"
	for i := 0; i < 14; i++ {
		if _, err := s.SubmitReport(ctx, fmt.Sprint(i), mask, "Ann", "#room", "feature", "A suggestion."); err != nil {
			t.Fatal(err)
		}
	}
	first, cursor, err := s.ListReports(ctx, "feature", "open", 0)
	if err != nil || len(first) != 12 || cursor != first[11].ID {
		t.Fatal(cursor, err, first)
	}
	last, next, err := s.ListReports(ctx, "feature", "open", cursor)
	if err != nil || len(last) != 2 || next != 0 || last[0].ID <= cursor {
		t.Fatal(next, err, last)
	}
	if err := s.SetPreference(ctx, mask, mask, "tone", "Be direct."); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPreference(ctx, mask, mask, "tone", strings.Repeat("<", 300)); !errors.Is(err, ErrPreferenceLimit) {
		t.Fatal("accepted oversized serialized preference", err)
	}
	got, err := s.ReplyPreferences(ctx, mask)
	if err != nil || got["tone"] != "Be direct." {
		t.Fatal("over-budget update overwrote previous preference", got, err)
	}
	if err := s.SetPreference(ctx, mask, mask, "tone", ""); err != nil {
		t.Fatal(err)
	}
	if got, err = s.ReplyPreferences(ctx, mask); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
}
