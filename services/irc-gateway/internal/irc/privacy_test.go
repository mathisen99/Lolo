package irc

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/lrstanley/girc"

	"lolo.local/irc-gateway/internal/control"
	"lolo.local/irc-gateway/internal/dashboard"
	"lolo.local/irc-gateway/internal/state"
)

func TestPrivateDataAcrossAllSinks(t *testing.T) {
	dir := t.TempDir()
	db, err := state.Open(dir, "libera", "run", "#test-room")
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
	var terminal bytes.Buffer
	j := state.StartJournal(db, &terminal)
	trace := control.New(pass, "configured-SASL-marker")
	stop, err := trace.Listen(dir, func(string) {})
	if err != nil {
		j.Close()
		t.Fatal(err)
	}
	defer stop()
	if err = control.Send(dir, control.Request{Channel: "#test-room", Seconds: 15}); err != nil {
		j.Close()
		t.Fatal(err)
	}
	g := Gateway{DB: db, Journal: j, Trace: trace, Config: Config{Nick: "Lolo"}}
	s := newSession(&g, &wire{outgoing: make(chan string, 40)}, "test")
	s.ready = true
	feed := func(line string) {
		t.Helper()
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	feed(":Lolo!bot@home JOIN #test-room")
	for _, line := range []string{
		":Me!i@h PRIVMSG #test-room :!verify " + pass, ":Me!i@h PRIVMSG Lolo :!verify " + pass, ":Me!i@h PRIVMSG Lolo :!verify wrong-pass-marker extra",
		":Me!i@h PRIVMSG Lolo :private-text-marker", ":Me!i@h PRIVMSG #test-room :configured-SASL-marker",
		":net 900 Lolo #account-marker :signed in", ":net MODE #test-room +k channel-key-marker", ":net 324 Lolo #test-room +k channel-key-marker", "PASS server-pass-marker",
		":Me!i@h PRIVMSG #test-room :/msg NickServ IDENTIFY nick-password-marker",
		":Me!i@h PRIVMSG #test-room :Lolo join #private join-key-marker",
		":Me!i@h PRIVMSG #test-room :Lolo join #private join-key-marker only if invited",
		":Me!i@h PRIVMSG #test-room :Lolo, why did Kai join #private join-key-marker yesterday?",
		":Me!i@h PRIVMSG #test-room :Lolo, join the channel #private join-key-marker",
		":Me!i@h PRIVMSG #test-room :public-trace-marker", ":Me!i@h PRIVMSG #else :wrong-scope-marker",
	} {
		feed(line)
	}
	if err = control.Send(dir, control.Request{}); err != nil {
		t.Fatal(err)
	}
	feed(":Me!i@h PRIVMSG #test-room :disabled-trace-marker")
	j.Close()
	v := &dashboard.Viewer{Dir: dir}
	defer v.Close()
	server := httptest.NewServer(v.Handler())
	defer server.Close()
	res, err := http.Get(server.URL + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	history, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest("GET", server.URL+"/api/stream?after=0", nil)
	if err != nil {
		t.Fatal(err)
	}
	client := http.Client{Timeout: 3 * time.Second}
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	stream := make([]byte, 0)
	buf := make([]byte, 4096)
	for !bytes.Contains(stream, []byte(": heartbeat")) {
		n, e := res.Body.Read(buf)
		stream = append(stream, buf[:n]...)
		if e != nil {
			break
		}
	}
	res.Body.Close()
	var all string
	if err = db.QueryRow("SELECT group_concat(summary||detail||channel||COALESCE(body,''),' ') FROM events").Scan(&all); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"terminal": terminal.String(), "SQLite": all, "HTTP": string(history), "SSE": string(stream)} {
		for _, secret := range []string{pass, "wrong-pass-marker", "account-marker", "private-text-marker", "configured-SASL-marker", "channel-key-marker", "server-pass-marker", "nick-password-marker", "join-key-marker", "wrong-scope-marker", "disabled-trace-marker"} {
			if strings.Contains(text, secret) {
				t.Errorf("secret reached %s", name)
			}
		}
		if strings.Contains(text, "public-trace-marker") != (name != "terminal") {
			t.Errorf("trace body visibility in %s", name)
		}
	}
}
