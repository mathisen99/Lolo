package feedwatch

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"slices"
	"strings"
	"unicode"

	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
}
func informative(word string) bool {
	const common = " a an as at by in is it of on or to the and for with from that this have says news after over about will into its updates stories "
	return len(word) >= 2 && !strings.Contains(common, " "+word+" ")
}

func phrases(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if term := strings.Join(words(p), " "); term != "" {
			out = append(out, term)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
func NormalizeTerms(s string) string { return strings.Join(phrases(s), ", ") }
func feedPhraseMatcher(i v1.FeedItem) func(string) bool {
	content := " " + strings.Join(words(i.Title+" "+i.Summary), " ") + " "
	return func(term string) bool { return term != "" && strings.Contains(content, " "+term+" ") }
}
func localMatch(w state.FeedWatch, i v1.FeedItem) (match, known bool) {
	if w.Topic == "" {
		return true, true
	}
	contains := feedPhraseMatcher(i)
	if slices.ContainsFunc(phrases(w.Terms), contains) {
		return true, true
	}
	if slices.ContainsFunc(phrases(w.Hints), contains) {
		return false, false
	}
	// Saved hints encode ambiguous vocabulary for the particular watch. Only
	// fall back to descriptive topic words when no hints were supplied.
	if w.Hints == "" && slices.ContainsFunc(words(w.Topic), func(term string) bool { return informative(term) && contains(term) }) {
		return false, false
	}
	return false, true
}

type candidate struct {
	item                v1.FeedItem
	key, id, url, event string
	match, known        bool
	near                []state.FeedArticle
}

func digest(values ...string) string {
	h := sha256.Sum256([]byte(strings.Join(values, "\x00")))
	return hex.EncodeToString(h[:])
}
func canonical(raw string) string {
	u, e := url.Parse(raw)
	if e != nil {
		return raw
	}
	u.Fragment = ""
	u.Host = strings.ToLower(u.Host)
	q := u.Query()
	for k := range q {
		if strings.HasPrefix(strings.ToLower(k), "utm_") || k == "fbclid" || k == "gclid" {
			q.Del(k)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}
func newCandidate(w state.FeedWatch, i v1.FeedItem) candidate {
	u := canonical(i.URL)
	return candidate{item: i, id: digest(w.Source, i.ID), url: u, event: digest(u), key: digest(strings.ToLower(w.Topic), w.Terms, w.Hints, i.Title, i.Summary)}
}

// Exact normalized headlines are high-confidence repeats. Other reports with
// overlapping distinctive words are candidates for the semantic comparison.
func related(item v1.FeedItem, recent []state.FeedArticle) (string, []state.FeedArticle) {
	title := strings.Join(words(item.Title), " ")
	significant := func(s string) map[string]bool {
		set := map[string]bool{}
		for _, w := range words(s) {
			if len(w) >= 3 && informative(w) {
				set[w] = true
			}
		}
		return set
	}
	terms := significant(item.Title + " " + item.Summary)
	type scored struct {
		a state.FeedArticle
		n int
	}
	var scores []scored
	for _, a := range recent {
		sameTitle := strings.Join(words(a.Title), " ") == title
		if sameTitle && (a.Summary == item.Summary || (a.Summary == "" || item.Summary == "") && len(words(title)) >= 4) {
			return a.Event, nil
		}
		n := 0
		for w := range significant(a.Title + " " + a.Summary) {
			if terms[w] {
				n++
			}
		}
		if n >= 2 || sameTitle {
			scores = append(scores, scored{a, n})
		}
	}
	slices.SortStableFunc(scores, func(a, b scored) int { return b.n - a.n })
	var near []state.FeedArticle
	seen := map[string]bool{}
	for _, s := range scores {
		if !seen[s.a.Event] {
			a := s.a
			a.Summary = clip(a.Summary, 120)
			near = append(near, a)
			seen[a.Event] = true
		}
		if len(near) == 2 {
			break
		}
	}
	return "", near
}
func clip(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	for i := range s {
		if i >= maxBytes {
			return s[:i]
		}
	}
	return s
}
