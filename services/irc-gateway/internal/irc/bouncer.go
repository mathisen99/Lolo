package irc

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

type Bouncer struct {
	Address, Username, Password string
	certificateSHA256           []byte
}

func bouncerFromEnv() (*Bouncer, error) {
	b := Bouncer{Address: os.Getenv("IRC_BOUNCER_ADDRESS"), Username: os.Getenv("IRC_BOUNCER_USERNAME"), Password: os.Getenv("IRC_BOUNCER_PASSWORD")}
	pin := os.Getenv("IRC_BOUNCER_CERT_SHA256")
	if b.Address == "" && b.Username == "" && b.Password == "" && pin == "" {
		return nil, nil
	}
	host, port, err := net.SplitHostPort(b.Address)
	n, e := strconv.Atoi(port)
	if err != nil || e != nil || host == "" || n < 1 || n > 65535 {
		return nil, errors.New("IRC_BOUNCER_ADDRESS must be host:port")
	}
	user, network, ok := strings.Cut(b.Username, "/")
	if !ok || user == "" || network == "" || strings.Contains(network, "/") || strings.ContainsAny(b.Username, " :\t\r\n\x00") {
		return nil, errors.New("IRC_BOUNCER_USERNAME must be user/network")
	}
	if b.Password == "" || strings.ContainsAny(b.Password, "\r\n\x00") || len("PASS :"+b.Username+":"+b.Password) > 510 {
		return nil, errors.New("invalid IRC_BOUNCER_PASSWORD")
	}
	if pin != "" {
		b.certificateSHA256, err = hex.DecodeString(strings.ReplaceAll(pin, ":", ""))
		if err != nil || len(b.certificateSHA256) != sha256.Size {
			return nil, errors.New("IRC_BOUNCER_CERT_SHA256 must be a SHA-256 certificate fingerprint")
		}
	}
	return &b, nil
}

func (c Config) connectAddress() string {
	if c.Bouncer != nil {
		return c.Bouncer.Address
	}
	return c.Address
}

func (c Config) clientTLS(host string) *tls.Config {
	conf := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	if c.Bouncer == nil || len(c.Bouncer.certificateSHA256) == 0 {
		return conf
	}
	// The privately provisioned leaf pin authenticates a self-signed listener.
	conf.InsecureSkipVerify = true
	conf.VerifyConnection = func(state tls.ConnectionState) error {
		if len(state.PeerCertificates) == 0 {
			return errors.New("missing bouncer certificate")
		}
		cert := state.PeerCertificates[0]
		sum := sha256.Sum256(cert.Raw)
		now := time.Now()
		if !bytes.Equal(sum[:], c.Bouncer.certificateSHA256) || now.Before(cert.NotBefore) || now.After(cert.NotAfter) {
			return errors.New("bouncer certificate does not match the configured pin or validity period")
		}
		return nil
	}
	return conf
}
