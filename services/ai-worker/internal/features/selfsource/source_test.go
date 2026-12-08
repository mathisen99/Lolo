package selfsource

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestSnapshotContainsOnlyReviewedSource(t *testing.T) {
	raw, err := os.ReadFile("public.sha256")
	if err != nil {
		t.Fatal(err)
	}
	files, err := snapshot()
	if err != nil {
		t.Fatal(err)
	}
	manifest := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(files) == 0 || len(manifest) != len(files) {
		t.Fatal("snapshot and manifest differ")
	}
	const root = "../../../../.."
	_, gatewayErr := os.Stat(filepath.Join(root, "services/irc-gateway/go.mod"))
	for i, f := range files {
		text := strings.Join(f.Lines, "\n") + "\n"
		if fmt.Sprintf("%x  %s", sha256.Sum256([]byte(text)), f.Path) != manifest[i] {
			t.Fatalf("unreviewed content or path at %d", i)
		}
		// In the full Lolo checkout, also catch drift from the code being built.
		if gatewayErr == nil {
			original, err := os.ReadFile(filepath.Join(root, f.Path))
			if err != nil || string(original) != text {
				t.Fatalf("review and refresh %s", f.Path)
			}
		}
	}
}

func TestLookupBoundariesAndProvenance(t *testing.T) {
	const file = "services/irc-gateway/internal/conversation/history.go"
	r := Inspect("search", "const recentlines", file, "")
	if r.Status != "ok" || r.Count != 1 {
		t.Fatal(r)
	}
	hit := r.Data.(page).Entries[0]
	read := Inspect("read", "", hit.Path, strconv.Itoa(hit.Line))
	if hit.Text != "const RecentLines = 100" || read.Data.(excerpt).Start != hit.Line || read.Data.(excerpt).Lines[0] != hit.Text {
		t.Fatal(hit, read)
	}
	p := Inspect("list", "", "", "").Data.(page)
	files, err := snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var paths []entry
	for {
		paths = append(paths, p.Entries...)
		if p.Next == 0 {
			break
		}
		if p.Next != len(paths)+1 {
			t.Fatalf("invalid list cursor %d", p.Next)
		}
		p = Inspect("list", "", "", strconv.Itoa(p.Next)).Data.(page)
	}
	if len(paths) != len(files) {
		t.Fatal("incomplete reviewed path index")
	}
	for i, f := range files {
		if paths[i].Path != f.Path {
			t.Fatalf("unexpected path %s", paths[i].Path)
		}
	}
	p = Inspect("search", "^package ", "", "").Data.(page)
	second := Inspect("search", "^package ", "", strconv.Itoa(p.Next)).Data.(page)
	if p.Next != len(p.Entries)+1 || len(second.Entries) == 0 || second.Entries[0].Path <= p.Entries[len(p.Entries)-1].Path {
		t.Fatal("invalid pagination")
	}
	for _, path := range []string{"../../.git/config", "/etc/passwd", "proc/self/environ", "services/ai-worker/.env", "services/ai-worker/internal/features/suno/account.go", "https://example.com/file.go"} {
		for _, action := range []string{"read", "search"} {
			query := ""
			if action == "search" {
				query = "package"
			}
			r := Inspect(action, query, path, "")
			if r.Status != "source_not_in_snapshot" || r.Data != nil {
				t.Fatal(path, r)
			}
		}
	}
	if r := Inspect("read", "", file, "-5"); r.Status != "invalid_arguments" {
		t.Fatal(r)
	}
}

func TestSourcePermalinks(t *testing.T) {
	const sha = "fedcba9876543210fedcba9876543210fedcba98"
	const path = "services/irc-gateway/internal/conversation/history.go"
	const base = "https://github.com/mathisen99/Lolo/blob/" + sha + "/" + path
	old := revision
	t.Cleanup(func() { revision = old })
	revision = sha
	repo := Inspect("repository", "", "", "")
	if repo.Status != "ok" || !slices.Equal(repo.SourceURLs, []string{repository, repository + "/releases/latest"}) || repo.Data.(map[string]string)["linux_packages"] != repository+"/releases/latest" || repo.Data.(map[string]string)["version"] != "8.1.1" {
		t.Fatal(repo)
	}
	found := Inspect("search", "const RecentLines", path, "")
	hit := found.Data.(page).Entries[0]
	link := base + "#L" + strconv.Itoa(hit.Line)
	if hit.Permalink != link || !slices.Equal(found.SourceURLs, []string{link}) {
		t.Fatal(found)
	}
	lines := Inspect("read", "", path, "2-4")
	if lines.Count != 3 || !slices.Equal(lines.SourceURLs, []string{base + "#L2-L4"}) || lines.Data.(excerpt).Next != 0 {
		t.Fatal(lines)
	}
	for _, start := range []string{"0", "-2", "7-2", "1-", "4-5-6", "four"} {
		if r := Inspect("read", "", path, start); r.Status != "invalid_arguments" || len(r.SourceURLs) != 0 {
			t.Fatal(r)
		}
	}
	for _, start := range []string{"9999", "9999-9999"} {
		if r := Inspect("read", "", path, start); r.Count != 0 || len(r.SourceURLs) != 0 {
			t.Fatal(r)
		}
	}
	revision = ""
	if r := Inspect("read", "", path, "2-4"); r.Count != 3 || len(r.SourceURLs) != 0 {
		t.Fatal(r)
	}
}

func TestBuildRevision(t *testing.T) {
	const sha = "fedcba9876543210fedcba9876543210fedcba98"
	old := archiveRevision
	t.Cleanup(func() { archiveRevision = old })
	archiveRevision = sha
	if committedRevision(nil) != sha {
		t.Fatal("archive build lost explicit revision")
	}
	for _, tc := range []struct{ vcs, rev, dirty, want string }{
		{"git", sha, "false", sha}, {"git", sha, "true", ""}, {"git", "", "false", ""},
		{"git", "main", "false", ""}, {"hg", sha, "false", ""}, {"git", sha, "", ""},
	} {
		settings := []debug.BuildSetting{{Key: "vcs", Value: tc.vcs}, {Key: "vcs.revision", Value: tc.rev}, {Key: "vcs.modified", Value: tc.dirty}}
		if got := committedRevision(settings); got != tc.want {
			t.Errorf("%v returned %q", tc, got)
		}
	}
}
