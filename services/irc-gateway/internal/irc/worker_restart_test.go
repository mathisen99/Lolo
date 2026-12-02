package irc

import (
	"encoding/json"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/workerclient"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWorkerReplacementOnSameIRCConnection(t *testing.T) {
	g := fixture(t)
	g.toolRequests = make(chan lookup) // The legacy worker can ignore the optional advertisement.
	socket := filepath.Join(t.TempDir(), "w.sock")
	start := func(h http.HandlerFunc) *http.Server {
		t.Helper()
		ln, err := net.Listen("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		s := &http.Server{Handler: h}
		go s.Serve(ln)
		return s
	}
	entered := make(chan struct{})
	old := start(func(w http.ResponseWriter, r *http.Request) { close(entered); <-r.Context().Done() })
	defer old.Close()
	g.Worker = workerclient.New(socket)
	l := connect(t, g)
	l.send(t, ":net 001 Lolo :welcome")
	if l.read(t) != "JOIN #test-room" {
		t.Fatal("missing join")
	}
	l.send(t, ":Lolo!b@home JOIN #test-room")
	if !strings.HasPrefix(l.read(t), "WHO ") {
		t.Fatal("missing WHO")
	}
	if l.read(t) != "MODE #test-room" {
		t.Fatal("missing MODE")
	}
	l.send(t, ":Mira!i@h PRIVMSG #test-room :Lolo waiting?")
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("worker not called")
	}
	l.send(t, "PING :ping")
	if l.read(t) != "PONG :ping" {
		t.Fatal("blocked PING")
	}
	l.send(t, ":Mira!i@h PRIVMSG Lolo :!join #secret")
	l.send(t, "PING :private-silent")
	if l.read(t) != "PONG :private-silent" {
		t.Fatal("unexpected private response")
	}
	old.Close()
	// Participation was still undecided when the worker stopped. Record the
	// failure privately and keep servicing the same IRC connection.
	deadline := time.Now().Add(2 * time.Second)
	for {
		var failed int
		if err := g.DB.QueryRow("SELECT count(*) FROM events WHERE name='ai.failure' AND outcome='worker_unavailable'").Scan(&failed); err != nil {
			t.Fatal(err)
		}
		if failed > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker loss was not logged")
		}
		time.Sleep(10 * time.Millisecond)
	}
	l.send(t, "PING :worker-offline")
	if got := l.read(t); got != "PONG :worker-offline" {
		t.Fatal(got)
	}
	replacement := start(func(w http.ResponseWriter, r *http.Request) {
		var q v1.Request
		json.NewDecoder(r.Body).Decode(&q)
		json.NewEncoder(w).Encode(v1.Reply{ID: q.ID, Answer: "Back online."})
	})
	defer replacement.Close()
	l.send(t, ":Mira!i@h PRIVMSG #test-room :Lolo back?")
	if got := l.read(t); got != "PRIVMSG #test-room :Mira: Back online." {
		t.Fatal(got)
	}
	l.cancel()
	if !strings.HasPrefix(l.read(t), "QUIT") {
		t.Fatal("missing QUIT")
	}
	l.end(t)
}
