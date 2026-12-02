package v1

import "testing"

func TestSocialAccountSelectors(t *testing.T) {
	for in, want := range map[string]string{"x:@Ann_5": "x:ann_5", "x:id:123": "x:id:123", "bluesky:Author.Bsky.Social": "bluesky:author.bsky.social", "bluesky:did:web:author.example": "bluesky:did:web:author.example"} {
		a, ok := ParseSocialSource(in)
		if !ok || a.Source() != want {
			t.Fatal(in, a)
		}
	}
	for _, s := range []string{"x:", "x:id:012", "x:longer_than_15_chars", "x:user/post", "x://host", "bluesky:nodomain", "bluesky:id.example:3000", "bluesky:did:plc:a", "bluesky:did:web:127.0.0.1", "bluesky:bad..example", "bluesky:abc.example?feed=1", "https://example.org/rss"} {
		if _, ok := ParseSocialSource(s); ok {
			t.Fatal(s)
		}
	}
}
