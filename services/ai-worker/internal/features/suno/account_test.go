package suno

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestWorkersShareOneRefresh(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := AccountFile()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeAccount(path, account{ClientID: "client", Refresh: "original", Expires: time.Now()}); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	old := httpClient
	httpClient = &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		if err := req.ParseForm(); err != nil || req.FormValue("refresh_token") != "original" || req.FormValue("resource") != Endpoint {
			t.Errorf("bad refresh request")
		}
		w := httptest.NewRecorder()
		w.WriteString(`{"access_token":"renewed","refresh_token":"rotated","expires_in":3600}`)
		return w.Result(), nil
	})}
	t.Cleanup(func() { httpClient = old })
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			token, err := accessToken(t.Context())
			if token != "renewed" || err != nil {
				t.Errorf("refresh failed: %v", err)
			}
		})
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal("refresh count", calls.Load())
	}
	if token, err := accessToken(context.Background()); err != nil || token != "renewed" {
		t.Fatal("saved token unavailable")
	}
}
