package botbin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"lolo.local/ai-worker/internal/features/publicweb"
)

func TestPagePublisher(t *testing.T) {
	const viewer = "https://botbin.net/site/aB0012cD3456"
	const script = "https://cdn.example.com/lib.js"
	const style = "https://cdn.example.com/style.css"
	const doc = "<link rel='Stylesheet' href='" + style + "'><script src='" + script + "'></script><script src='" + script + "'></script><img src='https://example.com/p.png'>"
	c := NewPages("paste-token", strings.Repeat("a", 64))
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("X-Lolo-Publisher") != c.key || r.Header.Get("Authorization") != "Bearer paste-token" {
			t.Error("missing publisher authentication")
		}
		var payload struct {
			HTML, Tier string
			Assets     map[string][]byte
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.HTML != doc || payload.Tier != "standard" || len(payload.Assets) != 2 || string(payload.Assets[script]) != "abc" {
			t.Error("invalid page payload", err)
		}
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(map[string]string{"viewer_url": viewer})
	}))
	defer endpoint.Close()
	c.endpoint = endpoint.URL
	calls := 0
	c.fetch = func(ctx context.Context, raw string, limit int64) (publicweb.File, error) {
		if (raw != script && raw != style) || limit != int64((1<<20)-3*calls) {
			t.Fatalf("unexpected dependency or remaining budget: %s %d", raw, limit)
		}
		calls++
		return publicweb.File{Bytes: []byte("abc")}, nil
	}
	got, err := c.Publish(t.Context(), doc, "standard")
	if err != nil || got != viewer || calls != 2 {
		t.Fatal(got, err, calls)
	}
}
func TestPageRoleLimitsAndDependencies(t *testing.T) {
	c := NewPages("token", strings.Repeat("a", 64))
	c.fetch = func(ctx context.Context, raw string, limit int64) (publicweb.File, error) {
		switch raw {
		case "https://cdn.example.com/large":
			return publicweb.File{Bytes: make([]byte, (1<<20)+1)}, nil
		default:
			t.Fatal("unexpected fetch", raw)
			return publicweb.File{}, nil
		}
	}
	for _, tc := range []struct{ html, tier, want string }{
		{strings.Repeat("x", 65<<10), "standard", "page_source_too_large"},
		{"<script src='http://example.com/lib'></script>", "standard", "page_dependency_requires_public_https"},
		{"<script src='https://cdn.example.com/large'></script>", "standard", "page_dependency_budget_exceeded"},
		{"<p>hi</p>", "forged", "unknown_page_tier"},
	} {
		if _, err := c.Publish(t.Context(), tc.html, tc.tier); err == nil || err.Error() != tc.want {
			t.Errorf("%s: %v", tc.want, err)
		}
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(map[string]string{"viewer_url": "https://botbin.net/settings"})
	}))
	defer s.Close()
	c.endpoint = s.URL
	if _, err := c.Publish(t.Context(), strings.Repeat("x", 65<<10), "extended"); err == nil || err.Error() != "invalid_page_receipt" {
		t.Fatal("extended role budget or receipt validation failed", err)
	}
}

func TestBrowserDocumentPassesThrough(t *testing.T) {
	doc := "<script type=module>import 'https://cdn.example/mod.js'</script>" + strings.Repeat("x", 513<<10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil || string(b) != doc || r.Header.Get("Content-Type") != "text/html; charset=utf-8" || r.Header.Get("X-Lolo-Publisher") == "" {
			t.Error("browser document was modified or misidentified")
		}
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(map[string]string{"viewer_url": "https://botbin.net/site/aB0012cD3456"})
	}))
	defer server.Close()
	c := NewPages("token", strings.Repeat("b", 64))
	c.endpoint = server.URL
	c.fetch = nil
	if _, err := c.Publish(t.Context(), doc, "browser"); err != nil {
		t.Fatal(err)
	}
}
