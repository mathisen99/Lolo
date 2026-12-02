package feeds

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"lolo.local/ai-worker/internal/features/publicweb"
	v1 "lolo.local/contracts/v1"
)

func TestRSSAndAtomPreservePositions(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"RSS", `<rss><channel><title>Daily</title><item><title>missing link</title></item><item><title>The report</title><pubDate>Tue, 01 Dec 2026 10:00:00 +0200</pubDate><guid>stable</guid><link>/articles/older</link><description><![CDATA[<b>older</b> news]]></description></item><item><link>/new</link><title>Newest</title></item></channel></rss>`},
		{"Atom", `<feed xmlns="http://www.w3.org/2005/Atom" xml:base="https://example.org/articles/"><title>Daily</title><entry><id>missing</id></entry><entry><title>The report</title><published>2026-12-01T08:00:00Z</published><id>stable</id><link rel="self" href="wrong"/><link href="older"/><summary>older news</summary></entry></feed>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name, _, items, e := parse([]byte(tc.body), "https://example.org/latest", 2)
			if e != nil || name != "Daily" || len(items) != 1 || items[0].Position != 2 || items[0].URL != "https://example.org/articles/older" || items[0].Summary != "older news" || items[0].Published != 1796112000 {
				t.Fatal(name, items, e)
			}
			if _, _, _, e = parse([]byte(tc.body+"<broken"), "https://example.org", 2); e == nil {
				t.Fatal("partial document accepted")
			}
		})
	}
}
func TestRankedAdapterReadsOnlyMissingTopPositions(t *testing.T) {
	q := v1.FeedFetch{Source: v1.HackerNewsTop, Limit: 3, Known: []v1.FeedItem{{ID: "21", Title: "cached", Position: 8}}}
	get := func(_ context.Context, u, etag, modified string, _ int64) (publicweb.ConditionalFile, error) {
		var body string
		switch {
		case strings.HasSuffix(u, "/topstories.json"):
			body = "[21,5,4,99]"
		case strings.HasSuffix(u, "/5.json"):
			body = `{"id":5,"type":"job"}`
		case strings.HasSuffix(u, "/4.json"):
			body = `{"id":4,"time":1796112000,"title":"Older story","type":"story","score":7}`
		default:
			t.Errorf("unnecessary fetch %s", u)
			return publicweb.ConditionalFile{}, fmt.Errorf("unexpected")
		}
		return publicweb.ConditionalFile{Bytes: []byte(body)}, nil
	}
	s := fetch(t.Context(), q, get)
	if s.Failure != "" || len(s.Items) != 2 || s.Items[0].ID != "21" || s.Items[0].Position != 1 || s.Items[1].Position != 3 || s.Items[1].Published != 1796112000 || s.Items[0].Published != 0 || s.Items[1].Score != 7 {
		t.Fatal(s)
	}
	s = fetch(t.Context(), q, func(ctx context.Context, u, a, b string, n int64) (publicweb.ConditionalFile, error) {
		if strings.HasSuffix(u, "/4.json") {
			return publicweb.ConditionalFile{}, fmt.Errorf("temporary")
		}
		return get(ctx, u, a, b, n)
	})
	if s.Failure == "" || len(s.Items) != 0 {
		t.Fatal("incomplete ranked list", s)
	}
}
