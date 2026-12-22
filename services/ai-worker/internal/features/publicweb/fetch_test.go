package publicweb

import (
	"net/http"
	"testing"
)

func TestPublicDestinationsAndRedirectPrivacy(t *testing.T) {
	for _, raw := range []string{
		"http://127.0.0.1/", "http://[::1]/", "https://[::ffff:10.1.1.1]/",
		"https://[fe80::1%25eth0]/", "http://169.254.169.254/", "https://100.64.1.5/",
		"https://router.internal/", "https://example.org:/", "https://guest@example.org/",
		"https://example.org\\path", "file:///tmp/test",
	} {
		if _, err := Parse(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	request := func(raw string) *http.Request {
		t.Helper()
		r, err := http.NewRequest("GET", raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Referer", "https://example.org/private")
		r.Header.Set("If-None-Match", "source")
		r.Header.Set("If-Modified-Since", "date")
		return r
	}
	from := request("https://example.org/feed")
	via := []*http.Request{from}
	same := request("https://example.org/feed2")
	if err := client.CheckRedirect(same, via); err != nil || same.Referer() != "" || same.Header.Get("If-None-Match") != "source" {
		t.Fatal("same origin", err)
	}
	for _, raw := range []string{"https://example.net/feed", "https://example.net/feed2"} {
		next := request(raw)
		if err := client.CheckRedirect(next, via); err != nil || len(next.Header) != 0 {
			t.Fatal("cross-origin metadata", err, next.Header)
		}
		via = append(via, next)
	}
	for _, raw := range []string{"http://example.org/feed", "https://127.0.0.1/"} {
		if client.CheckRedirect(request(raw), via) == nil {
			t.Errorf("accepted redirect to %s", raw)
		}
	}
}
