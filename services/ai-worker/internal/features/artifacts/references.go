package artifacts

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"lolo.local/contracts/ircformat"
)

type Receipt struct {
	Name      string `json:"name"`
	URL       string `json:"url"`
	Reference string `json:"reference"`
	handle    string
}

// Confirm is called in tool-call order, after the gateway acknowledges the upload.
func (s *Set) Confirm(handle, link string) Receipt {
	s.Lock()
	defer s.Unlock()
	for _, r := range s.receipts {
		if r.handle == handle {
			return r
		}
	}
	r := Receipt{s.files[handle].Name, link, fmt.Sprintf("[[file:%d]]", len(s.receipts)+1), handle}
	s.receipts = append(s.receipts, r)
	return r
}

var viewer = regexp.MustCompile("(?i)(?:https?://)?(?:(?:www|files)\\.)?botbin\\.net/[^\\s<>()\\[\\]\\x60]*")

// Render keeps captions attached to confirmed files even when publications finish out of order.
func (s *Set) Render(text string, observed []string) string {
	if s == nil {
		return text
	}
	s.Lock()
	defer s.Unlock()
	if len(s.receipts) == 0 {
		return text
	}
	var pairs []string
	var fallback []string
	known := slices.Clone(observed)
	for _, r := range s.receipts {
		pairs = append(pairs, r.Reference, r.URL)
		known = append(known, r.URL)
		fallback = append(fallback, r.Name+" "+r.URL)
	}
	text = strings.NewReplacer(pairs...).Replace(text)
	if strings.Contains(text, "[[file:") {
		return strings.Join(fallback, " · ")
	}
	if len(s.receipts) > 1 {
		for _, link := range viewer.FindAllString(ircformat.PlainLinks(text), -1) {
			if !slices.Contains(known, strings.TrimRight(link, ".,!?")) {
				return strings.Join(fallback, " · ")
			}
		}
	}
	return text
}
