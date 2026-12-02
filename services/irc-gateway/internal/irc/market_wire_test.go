package irc

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/lrstanley/girc"
)

const afterHoursMid = "afterhours mid: GSPC 7402.388 | NVDA 151.757 | ARM 173.957 | AMD 457.946 | NET 329.737 | DDOG 188.013 | TSLA 424.672 | SPCX 139.892 | ANT 111.669"

// A FIFO marker after handling ingress bounds the capture without a timing guess.
func marketWire(t *testing.T, s *session) func(string) []string {
	t.Helper()
	local, peer := net.Pipe()
	ctx, stop := context.WithCancel(t.Context())
	s.w = &wire{conn: local, events: make(chan *girc.Event, 8), outgoing: make(chan string, 256), failed: make(chan error, 1), sent: func(string) {}}
	s.w.start(ctx)
	t.Cleanup(func() { stop(); peer.Close(); local.Close(); s.w.wg.Wait() })
	reader := bufio.NewReader(peer)
	return func(body string) []string {
		t.Helper()
		input := ":" + testMarketMask + " PRIVMSG #robots :" + body + "\r\n"
		if len(input) > 512 {
			t.Fatalf("fixture ingress too large: %d bytes", len(input))
		}
		peer.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := fmt.Fprint(peer, input); err != nil {
			t.Fatal(err)
		}
		select {
		case e := <-s.w.events:
			if err := s.handle(e); err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("missing ingress")
		}
		const end = "NOTICE fixture :capture complete"
		s.w.send(end)
		var lines []string
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if line == end+"\r\n" {
				return lines
			}
			if !strings.HasPrefix(line, "PRIVMSG #robots :") || !strings.HasSuffix(line, "\r\n") || len(line) > 512 {
				t.Fatalf("unexpected wire line %q", line)
			}
			lines = append(lines, line)
		}
	}
}

func TestMarketAfterHoursSingleWireMessage(t *testing.T) {
	g := diskMarket(t)
	s := marketSession(t, g)
	at := time.Now().In(marketZone).Add(-time.Minute)
	saveMarket(t, g, testMarketMask, "#robots", "baseline", newClose, at)
	send := marketWire(t, s)
	lines := send(afterHoursMid)
	expected := "PRIVMSG #robots :| GSPC \x0304▼0.04%\x0f NVDA \x0304▼3.17%\x0f ARM \x0304▼3.08%\x0f AMD \x0304▼1.26%\x0f NET \x0304▼0.84%\x0f " +
		"DDOG \x0303▲1.70%\x0f TSLA \x0303▲0.05%\x0f SPCX \x0303▲1.74%\x0f ANT \x0303▲0.93%\x0f | 4 up / 5 down\r\n"
	if len(lines) != 1 || lines[0] != expected {
		t.Fatalf("wire lines %q", lines)
	}
	t.Logf("one IRC message, %d bytes including CRLF", len(lines[0]))
	if replay := send(afterHoursMid); len(replay) != 0 {
		t.Fatal("duplicate", replay)
	}
}

func TestMarketLargeMovesFitOneWireMessage(t *testing.T) {
	g := diskMarket(t)
	s := marketSession(t, g)
	var old, quotes []string
	for i := range 9 {
		symbol := fmt.Sprintf("LONGTICKERNAME%02d", i)
		price := "999999999999999999.999999999999"
		if i == 8 {
			price = "-" + price
		}
		old = append(old, symbol+" 0.000000000001")
		quotes = append(quotes, symbol+" "+price)
	}
	saveMarket(t, g, testMarketMask, "#robots", "baseline", "market close: "+strings.Join(old, "|"), time.Now().Add(-time.Minute))
	// The echo includes the server's sender prefix on the relayed wire.
	prefix := "lolo!ident@" + strings.Repeat(strings.Repeat("x", 48)+".", 4) + "example"
	s.members["#robots"][s.fold(s.nick)] = prefix
	send := marketWire(t, s)
	lines := send("afterhours mid: " + strings.Join(quotes, "|"))
	if len(lines) != 1 {
		t.Fatalf("wire: %q", lines)
	}
	line := lines[0]
	if line != "PRIVMSG #robots :| 8 up / 1 down\r\n" || len(line)+len(prefix)+2 > 512 {
		t.Fatal(line)
	}
	t.Logf("fallback %d bytes, %d including simulated server prefix", len(line), len(line)+len(prefix)+2)
}

func TestMarketManyPositionsOnWire(t *testing.T) {
	g := diskMarket(t)
	s := marketSession(t, g)
	body := "market mid: "
	n := 0
	appendQuote := func(symbol string) bool {
		part := symbol + " 1"
		if n > 0 {
			part = "|" + part
		}
		if len(":"+testMarketMask+" PRIVMSG #robots :"+body+part+"\r\n") > 512 {
			return false
		}
		body += part
		n++
		return true
	}
	for _, k := range "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789^" {
		appendQuote(string(k))
	}
	for i := 0; appendQuote(fmt.Sprintf("%02d", i)); i++ {
	}
	lines := marketWire(t, s)(body)
	if n < 90 || len(lines) != 1 || lines[0] != fmt.Sprintf("PRIVMSG #robots :| %d unknown\r\n", n) {
		t.Fatal(n, lines)
	}
	t.Logf("%d source positions, one %d-byte IRC message", n, len(lines[0]))
}
