package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"lolo.local/irc-gateway/internal/addressing"
)

type Trace struct {
	mu      sync.Mutex
	channel string
	until   time.Time
	secrets []string
}

func New(secrets ...string) *Trace { return &Trace{secrets: secrets} }
func (t *Trace) Capture(channel, body, mapping string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !time.Now().Before(t.until) || !addressing.Channel(channel) || addressing.Fold(t.channel, mapping) != addressing.Fold(channel, mapping) {
		return ""
	}
	return t.ChatText(body)
}

type Request struct {
	Channel string
	Seconds int
}

func (t *Trace) Listen(dir string, change func(string)) (func(), error) {
	path := filepath.Join(dir, "control.sock")
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("trace socket path occupied")
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err = os.Chmod(path, 0600); err != nil {
		l.Close()
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /trace", func(w http.ResponseWriter, r *http.Request) {
		var p Request
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		d.DisallowUnknownFields()
		if d.Decode(&p) != nil || p.Seconds < 0 || p.Seconds > 3600 || (p.Seconds == 0 && p.Channel != "") || (p.Seconds > 0 && !addressing.Channel(p.Channel)) {
			http.Error(w, "invalid trace request", 400)
			return
		}
		t.mu.Lock()
		t.channel = p.Channel
		t.until = time.Now().Add(time.Duration(p.Seconds) * time.Second)
		t.mu.Unlock()
		change(p.Channel)
		w.WriteHeader(204)
	})
	srv := &http.Server{Handler: mux, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second}
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.Serve(l) }()
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		srv.Shutdown(ctx)
		<-done
	}, nil
}
func Send(dir string, req Request) error {
	payload, err := json.Marshal(req)
	if err != nil {
		return err
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", filepath.Join(dir, "control.sock"))
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 4 * time.Second}
	res, err := client.Post("http://local/trace", "application/json", strings.NewReader(string(payload)))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 204 {
		return fmt.Errorf("trace request returned %s", res.Status)
	}
	return nil
}
