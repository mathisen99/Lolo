package irc

import (
	"github.com/lrstanley/girc"
	"lolo.local/irc-gateway/internal/state"
	"os"
	"strings"
	"testing"
)

func TestRestrictedNetworkAndPrivateOwnerClaim(t *testing.T) {
	g := fixture(t)
	g.Config.OnlyChannel = "#robots"
	g.Config.PrivateOwnerClaim = true
	g.Config.User = "Lolo"
	g.Config.Pass = "fixture"
	if err := g.DB.SetChannel("#robots", "#robots", true); err != nil {
		t.Fatal(err)
	}
	l := connect(t, g)
	l.send(t, ":net 903 Lolo :identified")
	if got := l.read(t); got != "CAP END" {
		t.Fatal(got)
	}
	l.send(t, ":net 001 Lolo :welcome")
	if got := l.read(t); got != "JOIN #robots" {
		t.Fatal(got)
	}
	l.send(t, ":net 005 Lolo CASEMAPPING=ascii :supported")
	l.send(t, ":Lolo!u@cloak JOIN #elsewhere")
	if got := l.read(t); got != "PART #elsewhere" {
		t.Fatal(got)
	}
	code, err := os.ReadFile(g.DB.ClaimFile())
	if err != nil {
		t.Fatal(err)
	}
	verify := " :VERIFY " + strings.TrimSpace(string(code))
	sender := ":Ow[ner!~me@Rizon-123.Example PRIVMSG "
	l.send(t, sender+"#robots"+verify)
	l.send(t, "@batch=history "+sender+"Lolo"+verify)
	l.send(t, sender+"Lolo :VERIFY wrong")
	if got := l.read(t); got != "NOTICE Ow[ner :Owner verification failed." {
		t.Fatal("wrong code response")
	}
	l.send(t, sender+"Lolo"+verify)
	if got := l.read(t); got != "NOTICE Ow[ner :Owner verified on this network." {
		t.Fatal("claim failed")
	}
	l.send(t, sender+"Lolo"+verify)
	if got := l.read(t); got != "NOTICE Ow[ner :Owner verification failed." {
		t.Fatal("claim reused")
	}
	for mask, want := range map[string]string{"ow[ner!~me@rizon-123.example": "owner", "ow{ner!~me@rizon-123.example": "normal", "ow[ner!~me@changed": "normal"} {
		if r, err := g.DB.Role(mask); err != nil || r != want {
			t.Fatalf("role %s, want %s", r, want)
		}
	}
	if m, err := g.DB.CaseMapping(); err != nil || m != "ascii" {
		t.Fatal("offline maintenance lost negotiated case mapping")
	}
	if _, err := os.Stat(g.DB.ClaimFile()); !os.IsNotExist(err) {
		t.Fatal("claim file survived")
	}
	other := fixture(t)
	if r, _ := other.DB.Role("ow[ner!~me@rizon-123.example"); r != "normal" {
		t.Fatal("cross-network role")
	}
}

func TestRestrictedNetworkSeed(t *testing.T) {
	db, err := state.Open(t.TempDir(), "irc.rizon.net", "run", "#robots")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rooms, err := db.Channels()
	if err != nil || len(rooms) != 1 || rooms[0] != "#robots" {
		t.Fatalf("seeded channels %v", rooms)
	}
	g := fixture(t)
	g.Config.OnlyChannel = "#robots"
	s := newSession(g, &wire{}, "test")
	if s.allowsChannel("#other") || !s.allowsChannel("#ROBOTS") {
		t.Fatal("channel restriction")
	}
	s.ready = true
	if err := s.handle(girc.ParseEvent(":friend!u@cloak INVITE Lolo :#other")); err != nil {
		t.Fatal(err)
	}
}

func TestInitialChannelSelection(t *testing.T) {
	t.Setenv("IRC_ONLY_CHANNEL", "")
	t.Setenv("IRC_INITIAL_CHANNEL", "")
	dir := t.TempDir()
	if db, err := state.Open(dir, "libera", "first", ""); err == nil {
		db.Close()
		t.Fatal("accepted a new network without a starting channel")
	}
	t.Setenv("IRC_INITIAL_CHANNEL", "#operator")
	cfg, err := ConfigFromEnv()
	if err != nil || cfg.InitialChannel != "#operator" || cfg.OnlyChannel != "" {
		t.Fatal(cfg.InitialChannel, err)
	}
	db, err := state.Open(dir, "libera", "first", cfg.InitialChannel)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = state.Open(dir, "libera", "restart", "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if rooms, err := db.Channels(); err != nil || len(rooms) != 1 || rooms[0] != "#operator" {
		t.Fatal(rooms, err)
	}
	t.Setenv("IRC_ONLY_CHANNEL", "#restricted")
	if cfg, err = ConfigFromEnv(); err != nil || cfg.InitialChannel != "#restricted" {
		t.Fatal(cfg.InitialChannel, err)
	}
	t.Setenv("IRC_INITIAL_CHANNEL", "not a channel")
	if _, err := ConfigFromEnv(); err == nil {
		t.Fatal("accepted an invalid starting channel")
	}
}
