// Package citations tracks public references returned as evidence to one agent.
package citations

import (
	"regexp"
	"slices"
	"strings"

	"lolo.local/ai-worker/internal/features/attachment"
	"lolo.local/ai-worker/internal/features/browserbase"
	"lolo.local/ai-worker/internal/features/publicweb"
	"lolo.local/ai-worker/internal/features/transcript"
	"lolo.local/ai-worker/internal/features/websearch"
	"lolo.local/ai-worker/internal/features/youtube"
	"lolo.local/contracts/ircformat"
	v1 "lolo.local/contracts/v1"
)

type Set map[string]bool

func URLs(r v1.ToolResult) []string {
	var links []string
	add := func(link string) {
		if _, err := publicweb.Parse(link); err == nil && !slices.Contains(links, link) {
			links = append(links, link)
		}
	}
	// Delegates can return verified observations even when the final draft failed.
	for _, link := range r.SourceURLs {
		add(link)
	}
	if r.Status != "ok" {
		return links
	}
	switch data := r.Data.(type) {
	case websearch.Findings:
		for _, src := range data.Citations {
			add(src.URL)
		}
	case browserbase.Page:
		if data.Text != "" {
			add(data.URL)
		}
	case transcript.Result:
		if len(data.Cues) > 0 {
			add(data.Source)
		}
	case youtube.Page:
		for _, item := range data.Items {
			if link, ok := item["url"].(string); ok {
				add(link)
			}
		}
	}
	return links
}

// Select returns the verified references in citation order and the choices
// that did not match evidence. Verified links printed in the answer also count.
func (s Set) Select(chosen []string, printed []string) (verified, rejected []string) {
	for _, link := range chosen {
		if !s[link] {
			rejected = append(rejected, link)
			continue
		}
		if !slices.Contains(verified, link) {
			verified = append(verified, link)
		}
	}
	for _, link := range printed {
		if candidate := strings.TrimSuffix(ircformat.LinkToken(link), "/"); !s[link] && v1.PasteViewerURL(candidate) {
			link = candidate
		}
		if s[link] && !slices.Contains(verified, link) {
			verified = append(verified, link)
		}
	}
	return verified, rejected
}

// A draft can mistype the case-sensitive ID even after reading the right
// paste. Only request a correction when there is actual paste evidence.
// Other shared links and current publication receipts remain valid too.
func (s Set) UnverifiedPaste(text string, observed []string) bool {
	if len(s) == 0 || !strings.Contains(text, "botbin.net/paste/") {
		return false
	}
	for _, link := range attachment.Links(ircformat.PlainLinks(text)) {
		link = strings.TrimSuffix(ircformat.LinkToken(link), "/")
		if !strings.HasPrefix(link, "https://botbin.net/paste/") || s[link] || slices.Contains(observed, link) {
			continue
		}
		for source := range s {
			if v1.PasteViewerURL(source) {
				return true
			}
		}
		return false
	}
	return false
}

var linkToken = regexp.MustCompile("[(<\\x60]?https?://[^\\s<>\"\\x60]+[>\\x60]?")

// Omit unlinks rejected citations while keeping their labels, nearby text and
// links included for other reasons, such as a tool's publication receipt.
func Omit(text string, rejected []string) string {
	if len(rejected) == 0 {
		return text
	}
	return linkToken.ReplaceAllStringFunc(ircformat.PlainLinks(text), func(token string) string {
		links := attachment.Links(token)
		if len(links) != 1 || !slices.Contains(rejected, links[0]) {
			return token
		}
		before, after, _ := strings.Cut(token, links[0])
		switch before {
		case "(":
			after = strings.TrimPrefix(after, ")")
		case "<":
			after = strings.TrimPrefix(after, ">")
		case "`":
			after = strings.TrimPrefix(after, "`")
		}
		return after
	})
}

func Include(text string, sources []string, present []string) string {
	var missing []string
	for _, link := range sources {
		if !slices.Contains(present, link) {
			missing = append(missing, link)
		}
	}
	if len(missing) > 0 {
		return strings.TrimSpace(text + " " + strings.Join(missing, " "))
	}
	return text
}
