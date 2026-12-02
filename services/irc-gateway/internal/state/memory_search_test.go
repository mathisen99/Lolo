package state

import (
	"context"
	"fmt"
	"testing"
	"time"

	v1 "lolo.local/contracts/v1"
)

func TestHistoryNeighborsAreNotMatches(t *testing.T) {
	s, err := Open(t.TempDir(), "network", "run", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Now().Truncate(time.Second)
	for i, body := range []string{"hello", "I like winter", "goodbye"} {
		l := v1.Line{MessageID: fmt.Sprint(i), Text: body, Speaker: "Mira", Person: "person"}
		if err := s.Remember("#room", "mira", "", at, l); err != nil {
			t.Fatal(err)
		}
	}
	q := MemoryQuery{Room: "#room", From: at, Until: at.Add(time.Second), Topic: "winter", View: "newest"}
	p, err := s.Recall(context.Background(), q)
	if err != nil || p.Total != 1 || len(p.Matches) != 1 || len(p.Context) != 2 || p.Context[0].MessageID != "0" || p.Context[1].MessageID != "2" {
		t.Fatal(p, err)
	}
	q.Offset = 6
	p, err = s.Recall(context.Background(), q)
	if err != nil || p.Total != 1 || len(p.Matches)+len(p.Context) != 0 {
		t.Fatal(p, err)
	}
	q.Topic = "summer"
	p, err = s.Recall(context.Background(), q)
	if err != nil || p.Total != 0 || len(p.Matches)+len(p.Context) != 0 {
		t.Fatal(p, err)
	}
}
