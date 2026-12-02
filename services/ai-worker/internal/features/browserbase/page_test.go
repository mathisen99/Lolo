package browserbase

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestReadAndRenderPermissions(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/fetch" {
			t.Error("unexpected render")
		}
		json.NewEncoder(w).Encode(map[string]any{"statusCode": 200, "contentType": "text/html", "content": body})
	}))
	defer srv.Close()
	c := New("test")
	c.endpoint = srv.URL
	authorize := func(op, url string) error {
		if op == "rendered" {
			return errors.New("not_permitted")
		}
		return nil
	}
	body = "<main><h2>Install</h2><pre>  print(1)\n</pre><a href='/docs'>Guide</a></main>"
	page, err := c.Read(context.Background(), "https://1.1.1.1/start", "fetch", authorize)
	if err != nil || !strings.Contains(page.Text, "## Install") || !strings.Contains(page.Text, "  print(1)") || !strings.Contains(page.Text, "https://1.1.1.1/docs") {
		t.Fatal(page, err)
	}
	body = "<html><main></main><script>hydrate()</script></html>"
	if page, err = c.Read(context.Background(), "https://1.1.1.1/start", "fetch", authorize); err != nil || !page.MayNeedJavaScript {
		t.Fatal(page, err)
	}
	if _, err = c.Read(context.Background(), "https://1.1.1.1/start", "render", authorize); err == nil || err.Error() != "not_permitted" {
		t.Fatal(err)
	}
	u, _ := url.Parse("https://1.1.1.1")
	if _, dynamic := extract("<main>hello world</main>", u); dynamic {
		t.Fatal("static page classified as dynamic")
	}
}
func TestPrivateDestinationRejected(t *testing.T) {
	for _, s := range []string{"http://127.0.0.1", "http://169.254.169.254", "https://[::1]", "https://user:pass@1.1.1.1", "http://192.168.0.1:9000", "file:///etc/passwd"} {
		if _, err := public(context.Background(), s); err == nil {
			t.Fatal(s)
		}
	}
}

func TestReadReportsOriginStatusAndClipping(t *testing.T) {
	var status atomic.Int32
	status.Store(http.StatusOK)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"statusCode": status.Load(), "contentType": "text/plain", "content": strings.Repeat("é", 6550)})
	}))
	defer srv.Close()
	c := New("test")
	c.endpoint = srv.URL
	const target = "https://1.1.1.1/post#reply"
	read := func() (Page, error) {
		return c.Read(context.Background(), target, "fetch", func(string, string) error { return nil })
	}
	page, err := read()
	if err != nil || !page.Truncated || len([]rune(page.Text)) != 6000 || page.URL != target {
		t.Fatalf("page truncated=%v URL=%s error=%v", page.Truncated, page.URL, err)
	}
	for code, want := range map[int]string{401: "page_access_denied", 403: "page_access_denied", 404: "page_not_found", 410: "page_not_found", 429: "page_rate_limited", 503: "page_unavailable"} {
		status.Store(int32(code))
		page, err = read()
		if err == nil || err.Error() != want || page.Text != "" {
			t.Fatalf("origin %d: %v", code, err)
		}
	}
}
