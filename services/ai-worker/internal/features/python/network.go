package python

import (
	"context"
	"errors"
	"lolo.local/ai-worker/internal/features/publicweb"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"
)

// Only this per-run socket is mounted in network mode. The requester supplies
// each URL explicitly. The isolated interpreter never joins the host network.
func broker(ctx context.Context, dir string, urls []string) (func(), error) {
	ln, err := net.Listen("unix", filepath.Join(dir, "fetch.sock"))
	if err != nil {
		return nil, err
	}
	var reads atomic.Int32
	srv := &http.Server{ReadTimeout: 2 * time.Second, WriteTimeout: 10 * time.Second, MaxHeaderBytes: 4096, BaseContext: func(net.Listener) context.Context { return ctx }, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := r.URL.Query().Get("url")
		if r.Method != "GET" || r.URL.Path != "/fetch" || !slices.Contains(urls, raw) || reads.Add(1) > 4 {
			http.Error(w, "denied", 403)
			return
		}
		f, err := publicweb.Fetch(r.Context(), raw, 32<<20)
		if errors.Is(err, publicweb.ErrTooLarge) {
			http.Error(w, "response exceeds 32 MiB", http.StatusRequestEntityTooLarge)
			return
		}
		if err != nil {
			http.Error(w, "unavailable", 502)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(f.Bytes)
	})}
	go srv.Serve(ln)
	return func() { srv.Close() }, nil
}
