package state

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	v1 "lolo.local/contracts/v1"
)

func TestSourcesFollowDeliveredAnswer(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir, "network", "one", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Millisecond)
	room, mask := "#one", "reader!u@fixture"
	person := db.MemoryPerson(room, mask)
	links := []string{"https://example.org/paper#findings", "https://example.org/data?id=2"}
	ask := v1.Line{MessageID: "question", Person: person, Text: "question"}
	reply := v1.Line{MessageID: "reply", ReplyTo: "question", Person: "bot", Text: "answer"}
	save := func(l v1.Line, at time.Time, server string, urls ...string) {
		t.Helper()
		if err := db.Remember(room, l.Person, server, at, l, urls...); err != nil {
			t.Fatal(err)
		}
	}
	save(ask, now, "")
	save(reply, now, "echo")
	save(reply, now, "", links...)
	reply.MessageID = "second"
	save(reply, now, "", links...)
	save(v1.Line{MessageID: "unrelated", Person: "bot", Text: "hello"}, now.Add(time.Second), "")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(dir, "network", "two", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	at := now.Add(time.Minute)
	for _, id := range []string{"question", "reply", "second"} {
		answer, err := db.SourcesForAnswer(context.Background(), room, id, at)
		if err != nil || !slices.Equal(answer.URLs, links) {
			t.Fatal(id, answer, err)
		}
	}
	latest, err := db.SourcesForAnswer(context.Background(), room, "", at)
	if err != nil || latest.MessageID != "unrelated" || len(latest.URLs) > 0 {
		t.Fatal(latest, err)
	}
	for _, tc := range []struct {
		room, id string
		at       time.Time
	}{{"#two", "reply", at}, {room, "missing", at}, {room, "reply", now.AddDate(0, 0, 91)}} {
		if _, err := db.SourcesForAnswer(context.Background(), tc.room, tc.id, tc.at); !errors.Is(err, sql.ErrNoRows) {
			t.Fatal(tc, err)
		}
	}
	if _, err := db.Exec("INSERT INTO users VALUES(?,?,'owner')", db.Network, "owner!u@fixture"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetRole(Actor{Mask: "owner!u@fixture"}, mask, "ignored"); err != nil {
		t.Fatal(err)
	}
	answer, err := db.SourcesForAnswer(context.Background(), room, "question", at)
	if err != nil || !slices.Equal(answer.URLs, links) {
		t.Fatal("ignore erased public evidence", answer, err)
	}
	if err := db.Prune(now.AddDate(0, 0, 91)); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM answer_sources").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}
