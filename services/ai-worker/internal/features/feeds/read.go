// Package feeds reads public publisher-ordered lists and classifies small batches.
package feeds

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
	"golang.org/x/sync/errgroup"
	"lolo.local/ai-worker/internal/features/publicweb"
	"lolo.local/ai-worker/internal/features/socialfeed"
	v1 "lolo.local/contracts/v1"
)

type getFile func(context.Context, string, string, string, int64) (publicweb.ConditionalFile, error)

func Fetch(ctx context.Context, q v1.FeedFetch) v1.FeedSnapshot {
	return fetch(ctx, q, publicweb.ConditionalGet)
}

func fetch(ctx context.Context, q v1.FeedFetch, get getFile) v1.FeedSnapshot {
	if q.Limit < 1 || q.Limit > v1.FeedLimit {
		return v1.FeedSnapshot{Failure: "invalid_arguments"}
	}
	if a, ok := v1.ParseSocialSource(q.Source); ok {
		return socialfeed.Fetch(ctx, a, q)
	}
	source := q.Source
	if source == v1.HackerNewsTop {
		source = "https://hacker-news.firebaseio.com/v0/topstories.json"
	}
	file, err := get(ctx, source, q.ETag, q.Modified, 2<<20)
	out := v1.FeedSnapshot{ETag: file.ETag, Modified: file.Modified, Unchanged: file.Unchanged, RetryAfter: file.RetryAfter}
	if err != nil {
		out.Failure = "feed_unavailable"
		return out
	}
	if out.Unchanged {
		return out
	}
	if q.Source == v1.HackerNewsTop {
		out.Name = "Hacker News"
		out.Ranked = true
		out.Items, err = topStories(ctx, file.Bytes, q, get)
	} else {
		out.Name, out.Description, out.Items, err = parse(file.Bytes, file.URL, q.Limit)
	}
	if err != nil {
		out.Items = nil
		out.Failure = "invalid_feed"
	}
	return out
}

// XML text constructs may hold CDATA, escaped HTML or nested Atom XHTML.
type textContent string

func (t *textContent) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	var b strings.Builder
	depth := 1
	for depth > 0 {
		tok, e := d.Token()
		if e != nil {
			return e
		}
		switch part := tok.(type) {
		case xml.CharData:
			b.Write(part)
		case xml.StartElement:
			depth++
			b.WriteByte(' ')
		case xml.EndElement:
			depth--
			if depth > 0 {
				b.WriteByte(' ')
			}
		}
	}
	*t = textContent(b.String())
	return nil
}

type entry struct {
	Published string      `xml:"published"`
	PubDate   string      `xml:"pubDate"`
	Title     textContent `xml:"title"`
	Links     []struct {
		Rel  string `xml:"rel,attr"`
		Href string `xml:"href,attr"`
		Text string `xml:",chardata"`
	} `xml:"link"`
	GUID        string      `xml:"guid"`
	ID          string      `xml:"id"`
	Description textContent `xml:"description"`
	Summary     textContent `xml:"summary"`
	Content     textContent `xml:"content"`
	Base        string      `xml:"http://www.w3.org/XML/1998/namespace base,attr"`
}
type channel struct {
	Description textContent `xml:"description"`
	Title       textContent `xml:"title"`
	Items       []entry     `xml:"item"`
}
type document struct {
	Subtitle textContent `xml:"subtitle"`
	XMLName  xml.Name
	Base     string      `xml:"http://www.w3.org/XML/1998/namespace base,attr"`
	Channel  *channel    `xml:"channel"`
	Title    textContent `xml:"title"`
	Entries  []entry     `xml:"entry"`
	Items    []entry     `xml:"item"`
}

func resolve(base, ref string) string {
	u, e := url.Parse(strings.TrimSpace(ref))
	if e != nil || strings.TrimSpace(ref) == "" {
		return ""
	}
	if b, e := url.Parse(base); e == nil {
		u = b.ResolveReference(u)
	}
	if _, e := publicweb.Parse(u.String()); e != nil {
		return ""
	}
	return u.String()
}

func plain(raw string, limit int) string {
	z := html.NewTokenizer(strings.NewReader(raw))
	var b strings.Builder
	for z.Next() != html.ErrorToken {
		if tok := z.Token(); tok.Type == html.TextToken {
			// Limit by UTF-8 bytes after collapsing formatting whitespace.
			b.WriteString(tok.Data)
			b.WriteByte(' ')
		}
	}
	s := strings.Join(strings.FieldsFunc(b.String(), func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }), " ")
	if len(s) > limit {
		s = s[:limit]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}

func parse(raw []byte, base string, limit int) (string, string, []v1.FeedItem, error) {
	var doc document
	d := xml.NewDecoder(bytes.NewReader(raw))
	d.CharsetReader = charset.NewReaderLabel
	if err := d.Decode(&doc); err != nil {
		return "", "", nil, err
	}
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", "", nil, err
		}
		switch t := tok.(type) {
		case xml.CharData:
			if len(bytes.TrimSpace(t)) == 0 {
				continue
			}
		case xml.Comment:
			continue
		}
		return "", "", nil, errors.New("trailing XML")
	}
	name, description, entries := doc.Title, doc.Subtitle, doc.Entries
	switch doc.XMLName.Local {
	case "rss", "RDF":
		if doc.Channel == nil {
			return "", "", nil, errors.New("missing channel")
		}
		name, description, entries = doc.Channel.Title, doc.Channel.Description, doc.Channel.Items
		if doc.XMLName.Local == "RDF" {
			entries = doc.Items
		}
	case "feed":
	default:
		return "", "", nil, errors.New("unsupported feed")
	}
	if doc.Base != "" {
		base = resolve(base, doc.Base)
	}
	items := make([]v1.FeedItem, 0, min(limit, len(entries)))
	for i, e := range entries[:min(limit, len(entries))] {
		itemBase := base
		if e.Base != "" {
			itemBase = resolve(base, e.Base)
		}
		link := ""
		for _, l := range e.Links {
			if l.Rel != "" && l.Rel != "alternate" {
				continue
			}
			ref := l.Href
			if strings.TrimSpace(ref) == "" {
				ref = l.Text
			}
			if link = resolve(itemBase, ref); link != "" {
				break
			}
		}
		if link == "" && strings.HasPrefix(e.GUID, "http") {
			link = resolve(base, e.GUID)
		}
		if link == "" {
			continue
		}
		id := e.ID
		if id == "" {
			id = e.GUID
		}
		if id == "" {
			id = link
		}
		sum := sha256.Sum256([]byte(id))
		summary := e.Summary
		if summary == "" {
			summary = e.Description
		}
		if summary == "" {
			summary = e.Content
		}
		title := plain(string(e.Title), 240)
		if title == "" {
			title = plain(string(summary), 240)
		}
		if title == "" {
			continue
		}
		var published time.Time
		if e.Published != "" {
			published, _ = time.Parse(time.RFC3339, e.Published)
		} else if e.PubDate != "" {
			published, _ = mail.ParseDate(e.PubDate)
		}
		var ts int64
		if !published.IsZero() {
			ts = published.Unix()
		}
		items = append(items, v1.FeedItem{Published: ts, ID: hex.EncodeToString(sum[:]), Title: title, URL: link, Summary: plain(string(summary), 480), Position: i + 1})
	}
	label := plain(string(name), 70)
	if label == "" {
		u, _ := url.Parse(base)
		if u != nil {
			label = plain(u.Hostname(), 70)
		}
	}
	return label, plain(string(description), 350), items, nil
}

func topStories(ctx context.Context, data []byte, q v1.FeedFetch, get getFile) ([]v1.FeedItem, error) {
	var ids []int64
	if err := json.Unmarshal(data, &ids); err != nil || len(ids) == 0 {
		return nil, errors.New("invalid ranked list")
	}
	known := map[string]v1.FeedItem{}
	for _, i := range q.Known {
		known[i.ID] = i
	}
	items := make([]v1.FeedItem, min(len(ids), q.Limit))
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(5)
	for i, n := range ids[:len(items)] {
		id := strconv.FormatInt(n, 10)
		if item, ok := known[id]; ok {
			item.Position = i + 1
			items[i] = item
			continue
		}
		group.Go(func() error {
			f, e := get(ctx, fmt.Sprintf("https://hacker-news.firebaseio.com/v0/item/%d.json", n), "", "", 256<<10)
			if e != nil {
				return e
			}
			var story struct {
				ID, Time               int64
				Score                  int
				Title, URL, Text, Type string
				Dead, Deleted          bool
			}
			if e = json.Unmarshal(f.Bytes, &story); e != nil || story.ID != n {
				return errors.New("incomplete ranked list")
			}
			if story.Dead || story.Deleted || story.Type != "story" {
				return nil
			}
			link := resolve("", story.URL)
			if link == "" {
				link = "https://news.ycombinator.com/item?id=" + id
			}
			items[i] = v1.FeedItem{Published: story.Time, ID: id, Title: plain(story.Title, 240), Summary: plain(story.Text, 480), URL: link, Position: i + 1, Score: story.Score}
			return nil
		})
	}
	if e := group.Wait(); e != nil {
		return nil, e
	}
	kept := items[:0]
	for _, item := range items {
		if item.Title != "" {
			kept = append(kept, item)
		}
	}
	return kept, nil
}
