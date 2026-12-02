package irc

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/lrstanley/girc"
)

type aiPacket struct {
	id, line string
	before   func() (bool, error)
	unsent   func() error
	written  func() error
	ctx      context.Context
}

type wire struct {
	aiOut    chan aiPacket
	aiSent   chan string
	conn     net.Conn
	mu       sync.Mutex
	events   chan *girc.Event
	readErr  error
	outgoing chan string
	failed   chan error
	wg       sync.WaitGroup
	sent     func(string)
}

func (w *wire) fail(err error) {
	select {
	case w.failed <- err:
	default:
	}
}
func (w *wire) write(line string) error { _, err := w.writeCount(line); return err }
func (w *wire) writeCount(line string) (int, error) {
	if len(line) > 510 || strings.ContainsAny(line, "\x00\r\n") {
		return 0, errors.New("invalid outbound IRC line")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	n, err := w.conn.Write([]byte(line + "\r\n"))
	if err != nil {
		w.fail(err)
		return n, err
	}
	cmd, _, _ := strings.Cut(line, " ")
	w.sent(cmd)
	return n, nil
}
func (w *wire) send(line string) {
	select {
	case w.outgoing <- line:
	default:
		w.fail(errors.New("outbound IRC queue full"))
	}
}
func (w *wire) start(ctx context.Context) {
	w.wg.Add(2)
	go func() {
		defer w.wg.Done()
		defer close(w.events)
		s := bufio.NewScanner(w.conn)
		s.Buffer(make([]byte, 4096), 16384)
		for s.Scan() {
			e := girc.ParseEvent(s.Text())
			if e == nil {
				continue
			}
			if e.Command == "PING" {
				if err := w.write("PONG :" + e.Last()); err != nil {
					w.readErr = err
					return
				}
			}
			select {
			case w.events <- e:
			case <-ctx.Done():
				return
			default:
				w.readErr = errors.New("inbound IRC queue full")
				return
			}
		}
		err := s.Err()
		if err == nil {
			err = errors.New("IRC connection closed")
		}
		w.readErr = err
	}()
	go func() {
		defer w.wg.Done()
		for {
			var line, id string
			var written, unsent func() error
			select {
			case <-ctx.Done():
				return
			case line = <-w.outgoing:
			case packet := <-w.aiOut:
				if packet.ctx.Err() != nil {
					continue
				}
				if packet.before != nil {
					ok, err := packet.before()
					if err != nil {
						w.fail(err)
						return
					}
					if !ok {
						continue
					}
				}
				line, id, written, unsent = packet.line, packet.id, packet.written, packet.unsent
			}
			if n, err := w.writeCount(line); err != nil {
				if n == 0 && unsent != nil {
					if releaseErr := unsent(); releaseErr != nil {
						w.fail(releaseErr)
					}
				}
				w.fail(err)
				return
			}
			if written != nil {
				if err := written(); err != nil {
					w.fail(err)
					return
				}
			}
			if id != "" {
				select {
				case w.aiSent <- id:
				case <-ctx.Done():
					return
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(350 * time.Millisecond):
			}
		}
	}()
}
