package openai

import (
	"context"
	"lolo.local/ai-worker/internal/features/botbin"
	"lolo.local/ai-worker/internal/features/browserbase"
	"os"
	"strings"
	"testing"
)

func TestInstalledPagePreview(t *testing.T) {
	link := os.Getenv("LOLO_TEST_PAGE_URL")
	if link == "" {
		t.Skip("requires a disposable Botbin page and Browserbase")
	}
	p, e := browserbase.New(os.Getenv("BROWSERBASE_API_KEY")).Preview(t.Context(), link, "", "mobile", "1")
	if e != nil || len(p.Screenshot) < 80 || len(p.Errors) > 0 || !strings.Contains(p.Text, "Clicked") {
		t.Fatal(e, p.Errors, p.Text, len(p.Screenshot))
	}
}
func TestInstalledPageRevision(t *testing.T) {
	link := os.Getenv("LOLO_TEST_PAGE_URL")
	if link == "" {
		t.Skip("requires a disposable Botbin page and Browserbase")
	}
	c := botbin.NewPages(os.Getenv("BOTBIN_TOKEN"), os.Getenv("BOTBIN_PAGE_KEY"))
	g := Generator{pages: c, browser: browserbase.New(os.Getenv("BROWSERBASE_API_KEY"))}
	ctx := context.WithValue(t.Context(), revisionKey{}, new(revisionDraft))
	auth := func(_, url string) error {
		if url != link {
			t.Fatal("incorrect original")
		}
		return nil
	}
	call := func(action, sel, value string) (outcome, error) {
		return g.revisePage(ctx, map[string]*string{"url": &link, "action": &action, "select": &sel, "value": &value}, auth)
	}
	if _, e := call("open", "", ""); e != nil {
		t.Fatal(e)
	}
	base := ctx.Value(revisionKey{}).(*revisionDraft).original
	before, after := "Original fixture", "Revised fixture"
	if strings.Contains(base.Source, after) {
		before, after = after, before
	}
	broken := base.Source + "<script>throw new Error('Fixture validation error')</script>"
	if _, e := call("edit", "", broken); e != nil {
		t.Fatal(e)
	}
	if _, e := call("preview", "", "mobile"); e != nil {
		t.Fatal(e)
	}
	if _, e := call("commit", "", ""); e == nil {
		t.Fatal("committed a broken preview")
	}
	if actual, e := c.Revision(ctx, link, "open", "", "", ""); e != nil || actual.Version != base.Version || actual.Source != base.Source {
		t.Fatal("failed preview changed original", e)
	}
	if _, e := call("edit", "", strings.Replace(base.Source, before, after, 1)); e != nil {
		t.Fatal(e)
	}
	if _, e := call("commit", "", ""); e == nil {
		t.Fatal("accepted unpreviewed revision")
	}
	r, e := call("preview", "1", "desktop")
	if e != nil || r.screenshot == "" {
		t.Fatal(e, r.result.Data)
	}
	if r, e = call("commit", "", ""); e != nil || r.detail != link {
		t.Fatal(e, r.result)
	}
	if want := os.Getenv("LOLO_TEST_PAGE_EXPIRY"); want != "" && r.result.Data.(map[string]string)["expires_at"] != want {
		t.Fatal("original expiration changed")
	}
	fresh, e := c.Revision(ctx, link, "open", "", "", "")
	if e != nil || fresh.Version == base.Version || !strings.Contains(fresh.Source, after) {
		t.Fatal(e)
	}
	if _, e = c.Revision(ctx, link, "preview", base.Version, base.Source, ""); e == nil {
		t.Fatal("accepted stale draft")
	}
}
