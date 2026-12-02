package state

import (
	"context"
	"fmt"
	v1 "lolo.local/contracts/v1"
	"strings"
	"testing"
	"time"
)

func TestScopedRecallAfterRestart(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, "libera", "first", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	mask := "mira!ident@verified"
	person := s.MemoryPerson("#a", mask)
	save := func(ch, who, body string, days int) {
		t.Helper()
		l := v1.Line{MessageID: fmt.Sprint(ch, body), Speaker: "Mira", Text: body, Person: s.MemoryPerson(ch, who)}
		if err := s.Remember(ch, "mira", "", now.AddDate(0, 0, -days), l); err != nil {
			t.Fatal(err)
		}
	}
	save("#a", mask, "I build wooden kayaks", 65)
	save("#a", mask, "I repair antique clocks", 91)
	save("#b", mask, "another room", 1)
	save("#a", "mira!ident@other", "different person", 1)
	for i := range 9 {
		save("#a", mask, fmt.Sprintf("hey %d", i), 2)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir, "libera", "second", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.MemoryPerson("#a", mask) != person || s.MemoryPerson("#b", mask) == person {
		t.Fatal("unstable or cross-channel identity")
	}
	if err = s.Prune(now); err != nil {
		t.Fatal(err)
	}
	var expired int
	if err = s.QueryRow("SELECT count(*) FROM memory WHERE body LIKE '%antique%'").Scan(&expired); err != nil || expired != 0 {
		t.Fatal(expired, err)
	}
	query := MemoryQuery{Room: "#a", Person: person, Self: true, View: "sample", From: now.AddDate(0, 0, -90), Until: now}
	rows, err := s.Recall(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	var text string
	for _, l := range rows.Matches {
		text += l.Text
	}
	if !strings.Contains(text, "wooden kayaks") || strings.Contains(text, "different") || strings.Contains(text, "another") {
		t.Fatal(text)
	}
	query.Topic = "wooden kayaks"
	rows, err = s.Recall(context.Background(), query)
	if err != nil || rows.Total != 1 || len(rows.Matches) != 1 {
		t.Fatal(rows, err)
	}
	if _, err = s.Exec("INSERT INTO users VALUES('libera','owner!x@y','owner')"); err != nil {
		t.Fatal(err)
	}
	if err = s.SetRole(Actor{Mask: "owner!x@y"}, mask, "ignored"); err != nil {
		t.Fatal(err)
	}
	rows, err = s.Recall(context.Background(), query)
	if err != nil || rows.Total != 1 || len(rows.Matches) != 1 {
		t.Fatal(rows, err)
	}
}
