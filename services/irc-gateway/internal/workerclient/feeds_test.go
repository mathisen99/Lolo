package workerclient

import (
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"

	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
)

func TestSocialReadNeverFallsBackToLegacyWorker(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "w")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var free, legacy atomic.Int32
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case v1.FreeSocialFetchPath:
			free.Add(1)
			http.NotFound(w, r)
		case v1.FeedFetchPath:
			legacy.Add(1)
			w.Write([]byte(`{"Name":"News"}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(400)
		}
	})}
	go server.Serve(listener)
	defer server.Close()
	client := New(sock)
	for _, s := range []string{"x:fixture", "x:id:123", "bluesky:bsky.app"} {
		_, err := client.FetchFeed(t.Context(), v1.FeedFetch{Source: s, Limit: 1})
		if !errors.Is(err, unixhttp.ErrEndpointMissing) {
			t.Fatalf("%s: %v", s, err)
		}
	}
	if free.Load() != 3 || legacy.Load() != 0 {
		t.Fatal(free.Load(), legacy.Load())
	}
	s, err := client.FetchFeed(t.Context(), v1.FeedFetch{Source: v1.HackerNewsTop, Limit: 1})
	if err != nil || s.Name != "News" || legacy.Load() != 1 {
		t.Fatal(s, err)
	}
}
