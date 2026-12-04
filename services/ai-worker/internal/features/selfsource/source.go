// Package selfsource inspects an immutable public source snapshot.
package selfsource

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"lolo.local/ai-worker/internal/release"
	v1 "lolo.local/contracts/v1"
)

//go:generate python3 pack.py
//go:embed public.json.gz
var archive []byte

type file struct {
	Path  string
	Lines []string
}

var snapshot = sync.OnceValues(func() ([]file, error) {
	r, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var files []file
	err = json.NewDecoder(r).Decode(&files)
	return files, err
})

type entry struct {
	Permalink string `json:"permalink,omitempty"`
	Path      string `json:"path"`
	Line      int    `json:"line,omitempty"`
	Text      string `json:"text,omitempty"`
	Before    string `json:"preceding_line,omitempty"`
	After     string `json:"following_line,omitempty"`
}

type page struct {
	Entries []entry `json:"entries"`
	Next    int     `json:"next_start,omitempty"`
}

type excerpt struct {
	Path  string   `json:"path"`
	Start int      `json:"first_line"`
	Lines []string `json:"lines"`
	Next  int      `json:"next_start,omitempty"`
}

func read(f file, start, last int) v1.ToolResult {
	first := min(start-1, len(f.Lines))
	end, size := first, 0
	for end < min(last, len(f.Lines)) && end-first < 100 {
		n := len(f.Lines[end]) + 1
		if size+n > 8192 && end > first {
			break
		}
		size += n
		end++
	}
	p := excerpt{Path: f.Path, Start: start, Lines: f.Lines[first:end]}
	if end < min(last, len(f.Lines)) {
		p.Next = end + 1
	}
	out := v1.ToolResult{Status: "ok", Count: end - first, Data: p}
	if link := permalink(f.Path, start, end); link != "" {
		out.SourceURLs = []string{link}
	}
	return out
}

func Inspect(action, query, path, start string) v1.ToolResult {
	if action == "repository" {
		if query != "" || path != "" || start != "" {
			return v1.ToolResult{Status: "invalid_arguments", Data: "For repository, leave query, path and start empty."}
		}
		downloads := repository + "/releases/latest"
		return v1.ToolResult{
			Status: "ok", Count: 1,
			Data:       map[string]string{"version": release.Version, "repository": repository, "linux_packages": downloads},
			SourceURLs: []string{repository, downloads},
		}
	}
	position, last := 1, math.MaxInt
	if action == "read" {
		first, through, bounded := strings.Cut(start, "-")
		if bounded {
			n, err := strconv.Atoi(through)
			if first == "" || err != nil || n < 1 {
				return v1.ToolResult{Status: "invalid_arguments", Data: "A read range needs positive first and last line numbers."}
			}
			start, last = first, n
		}
	}
	if start != "" {
		n, err := strconv.Atoi(start)
		if err != nil || n < 1 || n > last {
			return v1.ToolResult{Status: "invalid_arguments", Data: "Use a positive one-based start position. A read range must end at or after its start."}
		}
		position = n
	}
	query = strings.TrimSpace(query)
	var pattern *regexp.Regexp
	if len(query) > 256 || len(path) > 256 {
		return v1.ToolResult{Status: "invalid_arguments", Data: "query and path each fit in 256 bytes."}
	}
	switch action {
	case "list":
		query = strings.ToLower(query)
	case "search":
		if query == "" {
			return v1.ToolResult{Status: "invalid_arguments", Data: "Supply a search expression in query. Use list to browse a directory."}
		}
		var err error
		pattern, err = regexp.Compile("(?i)" + query)
		if err != nil {
			return v1.ToolResult{Status: "invalid_search_pattern", Data: "Use a Go regular expression, or search for a word in the source."}
		}
	case "read":
		if path == "" || query != "" {
			return v1.ToolResult{Status: "invalid_arguments", Data: "For read, provide an exact listed file in path and leave query empty."}
		}
	default:
		return v1.ToolResult{Status: "invalid_arguments", Data: "action must be repository, list, search or read."}
	}
	files, err := snapshot()
	if err != nil {
		return v1.ToolResult{Status: "source_unavailable"}
	}
	p := page{Entries: []entry{}}
	seen, size := 0, 0
	add := func(e entry) bool {
		seen++
		if seen < position {
			return true
		}
		n := len(e.Permalink) + len(e.Path) + len(e.Text) + len(e.Before) + len(e.After)
		if (action == "search" && len(p.Entries) == 24) || (size+n > 6400 && len(p.Entries) > 0) {
			p.Next = seen
			return false
		}
		size += n
		p.Entries = append(p.Entries, e)
		return true
	}
	matchedPath := false
filesLoop:
	for _, f := range files {
		if action == "read" {
			if path == f.Path {
				return read(f, position, last)
			}
			continue
		}
		if path != "" && f.Path != path && !strings.HasPrefix(f.Path, strings.TrimSuffix(path, "/")+"/") {
			continue
		}
		matchedPath = true
		if action == "list" {
			if strings.Contains(strings.ToLower(f.Path), query) && !add(entry{Path: f.Path}) {
				break
			}
			continue
		}
		for i, line := range f.Lines {
			if !pattern.MatchString(line) {
				continue
			}
			e := entry{Path: f.Path, Line: i + 1, Text: line, Permalink: permalink(f.Path, i+1, i+1)}
			if i > 0 {
				e.Before = f.Lines[i-1]
			}
			if i+1 < len(f.Lines) {
				e.After = f.Lines[i+1]
			}
			if !add(e) {
				break filesLoop
			}
		}
	}
	if path != "" && !matchedPath {
		return v1.ToolResult{Status: "source_not_in_snapshot"}
	}
	out := v1.ToolResult{Status: "ok", Count: len(p.Entries), Data: p}
	for _, hit := range p.Entries {
		if hit.Permalink != "" {
			out.SourceURLs = append(out.SourceURLs, hit.Permalink)
		}
	}
	return out
}
