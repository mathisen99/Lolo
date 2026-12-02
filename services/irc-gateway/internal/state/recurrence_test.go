package state

import (
	"testing"
	"time"
)

func TestWallClockRepeatAfterAbsence(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Mariehamn")
	for _, tc := range []struct {
		rule           string
		a, after, want string
	}{{"daily", "2026-03-27 09:00", "2026-03-29 08:55", "2026-03-29 09:00"}, {"monthly", "2026-01-31 10:00", "2026-02-15 11:00", "2026-02-28 10:00"}, {"monthly", "2026-01-31 10:00", "2026-02-28 11:00", "2026-03-31 10:00"}, {"fortnightly", "2026-03-01 09:00", "2026-03-28 20:00", "2026-03-29 09:00"}} {
		parse := func(s string) time.Time {
			v, e := time.ParseInLocation("2006-01-02 15:04", s, loc)
			if e != nil {
				t.Fatal(e)
			}
			return v
		}
		n, e := NextOccurrence(tc.rule, loc.String(), parse(tc.a), parse(tc.after))
		if e != nil || !n.Equal(parse(tc.want)) {
			t.Fatal(tc, n, e)
		}
	}
}
