package browserbase

import (
	"context"
	"strings"
	"testing"
)

type documentFixture struct{ reads int }

func (f *documentFixture) Read(ctx context.Context, url, mode string, auth Authorize) (Page, error) {
	f.reads++
	if e := auth("basic", url); e != nil {
		return Page{}, e
	}
	return clipped(url, strings.Repeat("å", 6000)+"final section"), nil
}
func TestWindowRetainsDocumentAndFindsAnchor(t *testing.T) {
	f := new(documentFixture)
	ctx := WithPageReads(context.Background())
	a := func(string, string) error { return nil }
	u := "https://example.org/doc"
	p, e := Window(ctx, f, u, "fetch", "", "", a)
	if e != nil || p.Next == "" {
		t.Fatal(p.Next, e)
	}
	p, e = Window(ctx, f, u, "fetch", "", p.Next, a)
	if p.Text != "final section" || e != nil || p.Truncated {
		t.Fatal(p.Text, e)
	}
	p, e = Window(ctx, f, u+"#section", "fetch", "", "", a)
	if e != nil || p.Text != "section" || p.URL != u+"#section" || f.reads != 1 {
		t.Fatal(p.Text, f.reads, e)
	}
}
