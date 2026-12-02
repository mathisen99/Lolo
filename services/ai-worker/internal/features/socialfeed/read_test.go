package socialfeed

import (
	"encoding/json"
	"io"
	v1 "lolo.local/contracts/v1"
	"net/http"
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

type roundTrip func(*http.Request) *http.Response

func (rt roundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	resp := rt(r)
	resp.Request = r
	return resp, nil
}
func reply(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}
func selector(t *testing.T, raw string) v1.SocialAccount {
	t.Helper()
	a, ok := v1.ParseSocialSource(raw)
	if !ok {
		t.Fatal(raw)
	}
	return a
}

func TestBlueskyPinsIdentityAndSkipsReposts(t *testing.T) {
	const did = "did:plc:abcdefghijklmnopqrstuvwx"
	const org = "elsewhere"
	calls := 0
	p := provider{client: &http.Client{Transport: roundTrip(func(r *http.Request) *http.Response {
		calls++
		if r.URL.Host != "public.api.bsky.app" || r.Header.Get("Authorization") != "" {
			t.Fatal(r.URL)
		}
		if calls == 1 {
			return reply(200, `{"handle":"fixture.bsky.social","did":"`+did+`"}`)
		}
		if r.URL.Query().Get("actor") != did {
			t.Fatal(r.URL)
		}
		if calls == 2 {
			return reply(200, `{"cursor":"second","feed":[{"reason":{"$type":"app.bsky.feed.defs#reasonRepost"},"post":{"author":{"did":"`+org+`"}}}]}`)
		}
		if calls != 3 || r.URL.Query().Get("cursor") != "second" {
			t.Fatal(r.URL)
		}
		data := map[string]any{"feed": []any{map[string]any{"post": map[string]any{"indexedAt": "2026-01-01T03:04:05Z", "uri": "at://" + did + "/app.bsky.feed.post/3post", "author": map[string]string{"did": did}, "record": map[string]string{"$type": "app.bsky.feed.post", "text": "Realm\n\x02" + strings.Repeat("地", 700)}}}}}
		b, _ := json.Marshal(data)
		return reply(200, string(b))
	})}}
	s := p.fetch(t.Context(), selector(t, "bluesky:fixture.bsky.social"), v1.FeedFetch{Limit: 10})
	if s.Failure != "" || s.AccountSource != "bluesky:"+did || len(s.Items) != 1 || s.Items[0].URL != "https://bsky.app/profile/"+did+"/post/3post" || !utf8.ValidString(s.Items[0].Title) || strings.ContainsAny(s.Items[0].Title, "\x02\n") || len(s.Items[0].Summary) > 1500 {
		t.Fatal(s)
	}
}

// Optional read-only check of the public app team's author feed.
func TestPublicBlueskyAuthorFeed(t *testing.T) {
	if os.Getenv("LOLO_TEST_PUBLIC_BLUESKY") != "1" {
		t.Skip("requires a public Bluesky read")
	}
	q := v1.FeedFetch{Source: "bluesky:bsky.app", Limit: 1}
	s := Fetch(t.Context(), selector(t, q.Source), q)
	if s.Failure != "" || len(s.Items) != 1 || !strings.HasPrefix(s.AccountSource, "bluesky:did:") || s.Name != "Bluesky @bsky.app" || !strings.HasPrefix(s.Items[0].URL, "https://bsky.app/profile/") {
		t.Fatalf("public check: %q, name %q, posts %d", s.Failure, s.Name, len(s.Items))
	}
}
