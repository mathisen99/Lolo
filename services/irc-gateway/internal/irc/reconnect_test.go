package irc

import (
	"bufio"
	"context"
	"net"
	"testing"
	"time"
)

func TestGatewayReconnectsAndRestoresMembership(t *testing.T) {
	g := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	peers := make(chan net.Conn)
	dial := func(ctx context.Context, id string) (net.Conn, error) {
		gateway, server := net.Pipe()
		select {
		case peers <- server:
			return gateway, nil
		case <-ctx.Done():
			gateway.Close()
			server.Close()
			return nil, ctx.Err()
		}
	}
	done := make(chan error, 1)
	go func() { done <- g.run(ctx, dial) }()
	for attempt := range 2 {
		var server net.Conn
		select {
		case server = <-peers:
		case <-time.After(4 * time.Second):
			t.Fatal("gateway did not connect")
		}
		defer server.Close()
		l := &link{peer: server, r: bufio.NewReader(server)}
		for _, want := range []string{"CAP LS 302", "NICK Lolo", "USER lolo 0 * :Lolo"} {
			if got := l.read(t); got != want {
				t.Fatal(got)
			}
		}
		l.send(t, ":net 001 Lolo :welcome")
		if got := l.read(t); got != "JOIN #test-room" {
			t.Fatal(got)
		}
		if attempt == 1 {
			cancel()
			if got := l.read(t); got != "QUIT :Lolo shutting down" {
				t.Fatal(got)
			}
		}
		server.Close()
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("gateway did not stop")
	}
}
