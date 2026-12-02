package attachment

import (
	"lolo.local/ai-worker/internal/features/publicweb"
	v1 "lolo.local/contracts/v1"
	"testing"
)

func TestAttachmentScopeAndType(t *testing.T) {
	raw := "https://example.org/fig(1).png?size=2"
	q := v1.Request{History: []v1.Line{{Speaker: "Mira", Text: "see (" + raw + ")."}}}
	if !Shared(q, raw) || Shared(q, raw+"0") {
		t.Fatal("wrong URL scope")
	}
	for _, tc := range []struct {
		body, typ, path string
		ok              bool
	}{{"%PDF-1.7\n", "application/octet-stream", "/download", true}, {"x,y\n1,2", "text/csv", "/sample", true}, {"<html></html>", "image/png", "/fake.png", false}, {"MZ\x00\x00", "text/plain", "/bad.txt", false}} {
		_, err := Identify(publicweb.File{Bytes: []byte(tc.body), Type: tc.typ, Path: tc.path})
		if (err == nil) != tc.ok {
			t.Error(tc, err)
		}
	}
}
