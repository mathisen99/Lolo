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
