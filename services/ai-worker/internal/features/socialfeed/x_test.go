package socialfeed

import (
	"encoding/json"
	v1 "lolo.local/contracts/v1"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestFreeXFeedPinsAuthorAndPaginates(t *testing.T) {
	t.Setenv("LOLO_X_BEARER_TOKEN", "must-never-be-sent")
	const profile = `{"code":200,"user":{"id":"54","screen_name":"Fixture","protected":false}}`
	row := func(id, author, text string, stamp int, rt bool) any {
		r := map[string]any{"id": id, "type": "status", "text": text, "created_timestamp": stamp, "author": map[string]any{"id": author, "protected": false}}
		if rt {
			r["reposted_by"] = map[string]string{"id": "54"}
		}
		return r
	}
	calls := 0
	p := provider{client: &http.Client{Transport: roundTrip(func(r *http.Request) *http.Response {
		calls++
		if r.URL.Scheme != "https" || r.URL.Host != "api.fxtwitter.com" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Fatal("unexpected host or credentials")
		}
		if calls == 1 {
			if r.URL.Path != "/2/profile/fixture" {
				t.Fatal(r.URL)
			}
			return reply(200, profile)
		}
		if r.URL.Path != "/2/profile/id:54/statuses" || r.URL.Query().Get("with_replies") != "1" {
			t.Fatal(r.URL)
		}
		var rows []any
		switch calls {
		case 2:
			rows = []any{row("9", "54", "pinned", 9, false), row("12", "77", "other", 12, false), row("13", "54", "repost", 13, true)}
		case 3:
			if r.URL.Query().Get("cursor") != "more" {
				t.Fatal(r.URL)
			}
			rows = []any{row("11", "54", "new post", 11, false), row("9", "54", "pinned", 9, false)}
		default:
			t.Fatal("unbounded requests")
		}
		b, _ := json.Marshal(map[string]any{"code": 200, "results": rows, "cursor": map[string]string{"bottom": "more"}})
		return reply(200, string(b))
	})}}
	s := p.fetch(t.Context(), selector(t, "x:@Fixture"), v1.FeedFetch{Limit: 2})
	if calls != 3 || s.Failure != "" || s.AccountSource != "x:id:54" || s.Name != "X @fixture" || len(s.Items) != 2 || s.Items[0].ID != "11" || s.Items[0].URL != "https://x.com/fixture/status/11" || s.Items[1].ID != "9" || s.Items[1].Position != 2 {
		t.Fatal(s, calls)
	}
}
func TestFreeXRefusesUnverifiedIdentityAndProviderErrors(t *testing.T) {
	for _, tc := range []struct{ name, selector, body, want string }{
		{"protected", "x:fixture", `{"code":200,"user":{"id":"1","screen_name":"fixture","protected":true}}`, "social_account_unavailable"},
		{"unconfirmed", "x:fixture", `{"code":200,"user":{"id":"1","screen_name":"fixture"}}`, "social_account_unavailable"},
		{"reassigned", "x:id:54", `{"code":200,"user":{"id":"1","screen_name":"fixture","protected":false}}`, "social_account_unavailable"},
		{"wrong handle", "x:fixture", `{"code":200,"user":{"id":"54","screen_name":"other","protected":false}}`, "social_account_unavailable"},
		{"renamed pinned", "x:id:54", `{"code":200,"user":{"id":"54","screen_name":"renamed","protected":false}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := provider{client: &http.Client{Transport: roundTrip(func(r *http.Request) *http.Response {
				if strings.HasSuffix(r.URL.Path, "/statuses") {
					return reply(200, `{"code":200,"results":[]}`)
				}
				return reply(200, tc.body)
			})}}
			s := p.fetch(t.Context(), selector(t, tc.selector), v1.FeedFetch{Limit: 5})
			if s.Failure != tc.want || len(s.Items) != 0 || tc.want == "" && s.Name != "X @renamed" {
				t.Fatal(s)
			}
		})
	}
	for _, code := range []int{302, 401, 402, 403, 429, 503} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			calls := 0
			p := provider{client: &http.Client{CheckRedirect: client.CheckRedirect, Transport: roundTrip(func(r *http.Request) *http.Response {
				calls++
				resp := reply(code, "")
				resp.Header.Set("Location", "https://elsewhere.example/")
				resp.Header.Set("Retry-After", "720")
				return resp
			})}}
			s := p.fetch(t.Context(), selector(t, "x:fixture"), v1.FeedFetch{Limit: 5})
			if calls != 1 || s.Failure == "" || code == 429 && (s.Failure != "social_rate_limited" || s.RetryAfter != 720) {
				t.Fatal(calls, s)
			}
		})
	}
}

func TestPublicFreeXAuthorFeed(t *testing.T) {
	if os.Getenv("LOLO_TEST_PUBLIC_FREE_X") != "1" {
		t.Skip("requires a public FxTwitter read")
	}
	q := v1.FeedFetch{Source: "x:id:11348282", Limit: 1}
	s := Fetch(t.Context(), selector(t, q.Source), q)
	if s.Failure != "" || s.AccountSource != q.Source || len(s.Items) != 1 || !strings.HasPrefix(s.Items[0].URL, "https://x.com/") {
		t.Fatal(s.Failure, s.AccountSource, len(s.Items))
	}
}

func TestPinnedXProfileOutage(t *testing.T) {
	const public = `{"type":"status","id":"90","created_timestamp":900,"text":"Limits reset","author":{"id":"54","screen_name":"Renamed","protected":false}}`
	for _, tc := range []struct {
		name, source            string
		status                  int
		body, retry, rows, want string
	}{
		{"missing profile", "x:id:54", 404, "", "", public, ""},
		{"provider outage", "x:id:54", 503, "", "", public, ""},
		{"missing in JSON", "x:id:54", 200, `{"code":404}`, "", public, ""},
		{"empty timeline", "x:id:54", 404, "", "", "", "social_account_unavailable"},
		{"other author", "x:id:54", 404, "", "", strings.Replace(public, `"54"`, `"99"`, 1), "social_account_unavailable"},
		{"repost", "x:id:54", 404, "", "", `{"reposted_by":{},` + public[1:], "social_account_unavailable"},
		{"unknown handle", "x:id:54", 404, "", "", strings.Replace(public, "Renamed", "id:999", 1), "invalid_feed"},
		{"protected post", "x:id:54", 404, "", "", strings.Replace(public, "false", "true", 1), "invalid_feed"},
		{"unconfirmed post", "x:id:54", 404, "", "", strings.Replace(public, "false", "null", 1), "invalid_feed"},
		{"setup needs a profile", "x:fixture", 404, "", "", "-", "social_account_unavailable"},
		{"protected profile", "x:id:54", 200, `{"code":200,"user":{"id":"54","screen_name":"fixture","protected":true}}`, "", "-", "social_account_unavailable"},
		{"denied", "x:id:54", 403, "", "", "-", "feed_unavailable"},
		{"rate limit", "x:id:54", 429, "", "3600", "-", "social_rate_limited"},
		{"maintenance", "x:id:54", 503, "", "3600", "-", "feed_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selector := selector(t, tc.source)
			calls := 0
			p := provider{client: &http.Client{Transport: roundTrip(func(r *http.Request) *http.Response {
				calls++
				if calls == 1 && r.URL.Path == "/2/profile/"+selector.Account {
					resp := reply(tc.status, tc.body)
					resp.Header.Set("Retry-After", tc.retry)
					return resp
				}
				if tc.rows == "-" || calls != 2 || r.URL.Path != "/2/profile/id:54/statuses" {
					t.Fatal("unexpected fallback", r.URL)
				}
				return reply(200, `{"code":200,"results":[`+tc.rows+`]}`)
			})}}
			s := p.fetch(t.Context(), selector, v1.FeedFetch{Limit: 5})
			if s.Failure != tc.want || tc.retry != "" && s.RetryAfter != 3600 {
				t.Fatal(s)
			}
			if tc.want == "" {
				if s.AccountSource != "x:id:54" || s.Name != "X @renamed" || len(s.Items) != 1 || s.Items[0].URL != "https://x.com/renamed/status/90" {
					t.Fatal(s)
				}
			} else if len(s.Items) != 0 || s.AccountSource != "" {
				t.Fatal("unverified items", s)
			}
		})
	}
}
