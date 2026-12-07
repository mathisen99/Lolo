package irc

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/lrstanley/girc"

	"lolo.local/irc-gateway/internal/control"
	"lolo.local/irc-gateway/internal/state"
)

func fixture(t *testing.T) *Gateway {
	t.Helper()
	db, err := state.Open(t.TempDir(), "libera", "run", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.PrepareClaim(); err != nil {
		t.Fatal(err)
	}
	if err = db.BeginRun(); err != nil {
		t.Fatal(err)
	}
	j := state.StartJournal(db, os.Stderr)
	t.Cleanup(func() { j.Close(); db.Close() })
	return &Gateway{Config: Config{Nick: "Lolo", RegistrationTimeout: 2 * time.Second, PingInterval: time.Hour, PongTimeout: time.Second}, DB: db, Journal: j, Trace: control.New()}
}

type link struct {
	peer   net.Conn
	r      *bufio.Reader
	cancel context.CancelFunc
	done   chan error
}

func connect(t *testing.T, g *Gateway) *link {
	t.Helper()
	a, b := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	l := &link{b, bufio.NewReader(b), cancel, make(chan error, 1)}
	go func() { l.done <- g.serve(ctx, "sample", a) }()
	t.Cleanup(func() { cancel(); b.Close() })
	if b := g.Config.Bouncer; b != nil {
		if got := l.read(t); got != "PASS :"+b.Username+":"+b.Password {
			t.Fatal("missing network-specific bouncer login")
		}
	}
	for _, want := range []string{"CAP LS 302", "NICK Lolo", "USER lolo 0 * :Lolo"} {
		if got := l.read(t); got != want {
			t.Fatalf("%q != %q", got, want)
		}
	}
	return l
}
func (l *link) read(t *testing.T) string {
	t.Helper()
	l.peer.SetReadDeadline(time.Now().Add(3 * time.Second))
	s, err := l.r.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(s)
}
func (l *link) send(t *testing.T, line string) {
	t.Helper()
	l.peer.SetWriteDeadline(time.Now().Add(2 * time.Second))
	if _, err := fmt.Fprint(l.peer, line+"\r\n"); err != nil {
		t.Fatal(err)
	}
}
func (l *link) end(t *testing.T) error {
	t.Helper()
	select {
	case err := <-l.done:
		return err
	case <-time.After(4 * time.Second):
		t.Fatal("session did not exit")
		return nil
	}
}
func TestSASLJoinAndKeepalive(t *testing.T) {
	g := fixture(t)
	g.Config.User = "bot"
	g.Config.Pass = "private-fixture"
	l := connect(t, g)
	l.send(t, ":net CAP * LS * :multi-prefix")
	l.send(t, ":net CAP * LS :sasl=PLAIN,EXTERNAL")
	if v := l.read(t); v != "CAP REQ :multi-prefix sasl" {
		t.Fatal(v)
	}
	l.send(t, ":net CAP * ACK :multi-prefix sasl")
	if v := l.read(t); v != "AUTHENTICATE PLAIN" {
		t.Fatal(v)
	}
	l.send(t, "AUTHENTICATE +")
	if v := l.read(t); !strings.HasPrefix(v, "AUTHENTICATE ") {
		t.Fatal("missing SASL response")
	}
	l.send(t, ":net 903 Lolo :ok")
	if v := l.read(t); v != "CAP END" {
		t.Fatal(v)
	}
	l.send(t, ":net 433 * Lolo :in use")
	if v := l.read(t); v != "NICK Lolo_" {
		t.Fatal(v)
	}
	l.send(t, ":net 001 Lolo_ :Welcome")
	if v := l.read(t); v != "JOIN #test-room" {
		t.Fatal(v)
	}
	l.send(t, "PING :server")
	if v := l.read(t); v != "PONG :server" {
		t.Fatal(v)
	}
	l.cancel()
	if v := l.read(t); !strings.HasPrefix(v, "QUIT ") {
		t.Fatal(v)
	}
	if err := l.end(t); err != nil {
		t.Fatal(err)
	}
}
func TestSASLRefusal(t *testing.T) {
	for _, line := range []string{":net CAP * LS :multi-prefix", ":net 904 * :bad password", ":net 001 Lolo :welcome"} {
		t.Run(line, func(t *testing.T) {
			g := fixture(t)
			g.Config.User = "bot"
			g.Config.Pass = "secret"
			l := connect(t, g)
			l.send(t, line)
			if err := l.end(t); !errors.Is(err, errAuth) {
				t.Fatal(err)
			}
		})
	}
}
func TestTimeoutAndReconnectState(t *testing.T) {
	g := fixture(t)
	g.Config.PingInterval = 50 * time.Millisecond
	g.Config.PongTimeout = 50 * time.Millisecond
	l := connect(t, g)
	l.send(t, ":net 001 Lolo :welcome")
	if got := l.read(t); got != "JOIN #test-room" {
		t.Fatal(got)
	}
	if got := l.read(t); !strings.HasPrefix(got, "PING :") {
		t.Fatal(got)
	}
	if err := l.end(t); err == nil || !strings.Contains(err.Error(), "PONG") {
		t.Fatal(err)
	}
	next := connect(t, g)
	next.send(t, ":net 001 Lolo :welcome")
	if got := next.read(t); got != "JOIN #test-room" {
		t.Fatal(got)
	}
	next.peer.Close()
	next.end(t)
}
func TestRolesCommandsAndRoster(t *testing.T) {
	g := fixture(t)
	w := &wire{outgoing: make(chan string, 100), failed: make(chan error, 1)}
	s := newSession(g, w, "c")
	s.ready = true
	feed := func(line string) {
		t.Helper()
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	feed(":Lolo!l@bot JOIN #test-room")
	feed(":net 005 Lolo CASEMAPPING=rfc1459 WHOX :supported")
	feed(":net 353 Lolo = #test-room :@Lolo Admin")
	feed(":net 354 Lolo 42 #test-room ident home Admin")
	feed(":net 366 Lolo #test-room :end")
	if m, ok := s.resolve("Admin"); !ok || m != "admin!ident@home" || !s.info["#test-room"].namesComplete {
		t.Fatal(m, ok)
	}
	readPass, err := os.ReadFile(g.DB.ClaimFile())
	if err != nil {
		t.Fatal(err)
	}
	pass := strings.TrimSpace(string(readPass))
	feed("@batch=old :Attacker!a@h PRIVMSG Lolo :!verify " + pass)
	feed(":Attacker!a@h PRIVMSG #test-room :!verify " + pass)
	feed(":Boss!i@cloak PRIVMSG Lolo :!verify " + pass)
	if role, _ := g.DB.Role("boss!i@cloak"); role == "owner" {
		t.Fatal("obsolete private claim accepted")
	}
	if err = g.DB.Claim(state.Actor{Mask: "boss!i@cloak"}, pass); err != nil {
		t.Fatal(err)
	}
	feed(":Boss!i@cloak JOIN #test-room")
	if r := modelChoice(t, s, "#test-room", "boss!i@cloak", "change_user_role", map[string]string{"nick": "Admin", "role": "admin", "scope": "network", "channel": ""}); r.Status != "ok" {
		t.Fatal(r)
	}
	feed(":Admin!ident@other JOIN #test-room")
	modelChoice(t, s, "#test-room", "admin!ident@other", "change_channel", map[string]string{"channel": "#fake", "action": "join"})
	feed(":Admin!ident@home JOIN #test-room")
	modelChoice(t, s, "#test-room", "admin!ident@home", "change_channel", map[string]string{"channel": "#second", "action": "join"})
	feed(":Lolo!l@bot JOIN #second")
	feed(":op!i@h KICK #second Lolo :bye")
	feed(":Admin!ident@home JOIN #test-room")
	modelChoice(t, s, "#test-room", "admin!ident@home", "change_channel", map[string]string{"channel": "#test-room", "action": "leave"})

	if ch, err := g.DB.Channels(); err != nil || len(ch) != 0 {
		t.Fatal(ch, err)
	}
	feed(":Admin!ident@home JOIN #test-room")
	modelChoice(t, s, "#test-room", "admin!ident@home", "change_channel", map[string]string{"channel": "#second", "action": "join"})
	if ch, err := g.DB.Channels(); err != nil || len(ch) != 1 || ch[0] != "#second" {
		t.Fatal(ch, err)
	}
	feed(":Lolo!l@bot JOIN #second")
	feed(":Lolo!l@bot PART #test-room")
	feed(":Admin!ident@home PRIVMSG #second :hello")
	feed(":Admin!ident@home NICK Changed")
	feed(":Changed!ident@home CHGHOST ident new")
	if m, ok := s.resolve("Changed"); !ok || m != "changed!ident@new" {
		t.Fatal(m)
	}
	feed(":Changed!ident@new JOIN #second")
	modelChoice(t, s, "#second", "changed!ident@new", "change_channel", map[string]string{"channel": "#fake", "action": "join"})
	feed(":Boss!i@cloak JOIN #second")
	modelChoice(t, s, "#second", "boss!i@cloak", "change_user_role", map[string]string{"nick": "Changed", "role": "ignored"})
	feed(":Changed!ident@new PRIVMSG #second :hello")
	if r, _ := g.DB.Role("changed!ident@new"); r != "ignored" {
		t.Fatal(r)
	}
	n := len(w.outgoing)
	feed(":Changed!ident@new PRIVMSG #second :Lolo, join #fake")
	if len(w.outgoing) != n {
		t.Fatal("ignored identity received a response")
	}
	feed(":Boss!i@cloak JOIN #second")
	modelChoice(t, s, "#second", "boss!i@cloak", "change_user_role", map[string]string{"nick": "Changed", "role": "delete"})
	feed(":Changed!ident@new PRIVMSG #second :hello")
	if r, _ := g.DB.Role("changed!ident@new"); r != "normal" {
		t.Fatal(r)
	}
	feed(":Changed!ident@new QUIT")
	if _, ok := s.resolve("Changed"); ok {
		t.Fatal("resolved a departed nick")
	}
	for len(w.outgoing) > 0 {
		if line := <-w.outgoing; line == "JOIN #fake" || strings.Contains(line, pass) {
			t.Fatal("unauthorized or secret-bearing output")
		}
	}
}
