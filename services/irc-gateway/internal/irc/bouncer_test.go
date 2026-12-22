package irc

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	v1 "lolo.local/contracts/v1"
)

func TestBouncerConfigAndPeerIdentity(t *testing.T) {
	t.Setenv("IRC_TLS_ADDRESS", "irc.example.org:6697")
	t.Setenv("IRC_SASL_USERNAME", "")
	t.Setenv("IRC_SASL_PASSWORD", "")
	t.Setenv("IRC_PRIVATE_OWNER_CLAIM", "true")
	t.Setenv("IRC_BOUNCER_ADDRESS", "bnc.example.org:1911")
	t.Setenv("IRC_BOUNCER_USERNAME", "bot/network")
	t.Setenv("IRC_BOUNCER_PASSWORD", "fixture")
	t.Setenv("IRC_BOUNCER_CERT_SHA256", "")
	c, err := ConfigFromEnv()
	if err != nil || c.Address != "irc.example.org:6697" || c.connectAddress() != "bnc.example.org:1911" || c.clientTLS("bnc.example.org").InsecureSkipVerify {
		t.Fatal("bouncer selection must preserve the network identity and verify TLS")
	}
	cert := &x509.Certificate{Raw: []byte("fixture cert"), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	sum := sha256.Sum256(cert.Raw)
	t.Setenv("IRC_BOUNCER_CERT_SHA256", hex.EncodeToString(sum[:]))
	c, err = ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	verify := c.clientTLS("bnc.example.org").VerifyConnection
	peer := tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}}
	if verify == nil || verify(peer) != nil || verify(tls.ConnectionState{}) == nil {
		t.Fatal("pinned peer verification failed")
	}
	cert.Raw = []byte("different cert")
	if verify(peer) == nil {
		t.Fatal("accepted mismatched certificate")
	}
	cert.Raw, cert.NotAfter = []byte("fixture cert"), time.Now().Add(-time.Minute)
	if verify(peer) == nil {
		t.Fatal("accepted expired certificate")
	}
	for _, tc := range []struct{ key, value string }{
		{"IRC_BOUNCER_USERNAME", "bot"}, {"IRC_BOUNCER_PASSWORD", "foo\r\nJOIN"},
		{"IRC_BOUNCER_ADDRESS", ""}, {"IRC_BOUNCER_CERT_SHA256", "bad"}, {"IRC_SASL_PASSWORD", "upstream"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			if _, err := ConfigFromEnv(); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}

func TestBouncerRegistrationAndDetach(t *testing.T) {
	g := fixture(t)
	g.Config.Bouncer = &Bouncer{Username: "bot/network", Password: "fixture"}
	l := connect(t, g)
	l.send(t, ":irc.znc.in CAP * LS :batch server-time sasl=*")
	if l.read(t) != "CAP REQ :batch server-time" {
		t.Fatal("unexpected bouncer capabilities")
	}
	l.send(t, ":irc.znc.in CAP * ACK :batch server-time")
	if l.read(t) != "CAP END" {
		t.Fatal("incomplete capability negotiation")
	}
	l.send(t, ":irc.znc.in 001 Lolo :Welcome")
	if l.read(t) != "JOIN #test-room" {
		t.Fatal("did not restore channel")
	}
	l.cancel()
	if data, err := l.r.ReadString('\n'); err == nil || strings.Contains(data, "QUIT") {
		t.Fatal("expected local detach")
	}
	if err := l.end(t); err != nil {
		t.Fatal(err)
	}
	refused := connect(t, g)
	refused.send(t, ":irc.znc.in 464 Lolo :Password incorrect")
	if err := refused.end(t); !errors.Is(err, errAuth) {
		t.Fatal("bouncer authentication refusal did not stop registration")
	}
}

func TestBouncerLateAccountCapabilities(t *testing.T) {
	g := fixture(t)
	g.Config.Bouncer = &Bouncer{Username: "bot/network", Password: "fixture"}
	w := &testWorker{calls: make(chan modelCall, 4)}
	g.Worker, g.toolRequests = w, make(chan lookup)
	if _, err := g.DB.Exec("INSERT INTO users VALUES(?,?,'owner')", g.DB.Network, "boss!i@home"); err != nil {
		t.Fatal(err)
	}
	l := connect(t, g)
	want := func(line string) {
		t.Helper()
		if got := l.read(t); got != line {
			t.Fatalf("got %q, want %q", got, line)
		}
	}
	l.send(t, ":znc CAP * LS :message-tags server-time")
	want("CAP REQ :server-time message-tags")
	l.send(t, ":znc CAP * ACK :server-time message-tags")
	want("CAP END")
	l.send(t, ":znc 001 Lolo :welcome")
	want("JOIN #test-room")
	l.send(t, ":znc CAP Lolo NEW :account-notify")
	want("CAP REQ :account-notify")
	l.send(t, ":znc CAP Lolo NEW :account-tag")
	want("CAP REQ :account-tag")
	l.send(t, ":znc CAP Lolo NEW :away-notify")
	l.send(t, ":znc CAP Lolo ACK :account-notify")
	l.send(t, ":Lolo!b@local JOIN #test-room")
	want("WHO #test-room")
	want("MODE #test-room")

	// ZNC can forward account metadata via message-tags before the ACK.
	l.send(t, "@account=Boss :Boss!i@home PRIVMSG #test-room :Lolo before ack")
	l.send(t, ":znc CAP Lolo ACK :account-tag")
	l.send(t, "@account=Other :Boss!i@home PRIVMSG #test-room :Lolo wrong account")
	l.send(t, "@account=Boss;msgid=verified :Boss!i@home PRIVMSG #test-room :Lolo hello")
	call := w.nextCall(t)
	if call.q.Ask.MessageID != "verified" || !call.q.OwnerBudget || !call.q.HostShell {
		t.Fatal("expected only the verified owner's mention")
	}
	call.answer <- v1.Reply{Answer: "Hello."}
	// The periodic network probe can run while channel writes are throttled.
	for {
		line := l.read(t)
		if line == "PRIVMSG #test-room :Boss: Hello." {
			break
		}
		if line != "PRIVMSG *status :ListNetworks" && line != "WHOIS Lolo Lolo" {
			t.Fatalf("unexpected IRC line %q", line)
		}
	}
	l.cancel()
	if err := l.end(t); err != nil {
		t.Fatal(err)
	}
}
