package browserbase

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

type documentsKey struct{}
type documents struct {
	sync.Mutex
	pages map[string]Page
}

func Window(ctx context.Context, c interface {
	Read(context.Context, string, string, Authorize) (Page, error)
}, raw, mode, find, cursor string, auth Authorize) (Page, error) {
	u, e := url.Parse(raw)
	if e != nil || len(find) > 300 {
		return Page{}, errURL
	}
	anchor := u.Fragment != "" && find == "" && cursor == ""
	fragment := u.EscapedFragment()
	if anchor {
		find = u.Fragment
	}
	u.Fragment = ""
	raw = u.String()
	key := mode + " " + raw
	d, _ := ctx.Value(documentsKey{}).(*documents)
	var p Page
	if d != nil {
		d.Lock()
		p = d.pages[key]
		d.Unlock()
	}
	if p.URL == "" {
		if cursor != "" {
			return Page{}, errors.New("cursor_document_unavailable")
		}
		p, e = c.Read(ctx, raw, mode, auth)
		if e != nil {
			return Page{}, e
		}
		if d != nil {
			d.Lock()
			if prev, ok := d.pages[key]; ok {
				p = prev
			} else if len(d.pages) < 16 {
				d.pages[key] = p
			} else {
				d.Unlock()
				return Page{}, errors.New("document_retention_limit")
			}
			d.Unlock()
		}
	} else {
		op := "basic"
		if mode == "render" {
			op = "rendered"
		}
		if e = auth(op, raw); e != nil {
			return Page{}, e
		}
	}
	if p.source == "" {
		p.source = p.Text
	}
	r := []rune(p.source)
	start := 0
	if cursor != "" {
		start, e = strconv.Atoi(cursor)
		if e != nil || start < 0 || start >= len(r) {
			return Page{}, errors.New("invalid_cursor")
		}
	}
	if find != "" {
		folded := strings.Map(unicode.ToLower, string(r[start:]))
		at := strings.Index(folded, strings.ToLower(find))
		if at < 0 {
			p.Text = ""
			p.Next = ""
			p.Truncated = p.SourceIncomplete
			p.Found = new(bool)
			return p, nil
		}
		start += len([]rune(folded[:at]))
		p.Found = new(bool)
		*p.Found = true
		if anchor {
			document, _, _ := strings.Cut(p.URL, "#")
			p.URL = document + "#" + fragment
		}
	}
	end := min(len(r), start+6000)
	p.Text = string(r[start:end])
	p.Truncated = end < len(r) || p.SourceIncomplete
	if end < len(r) {
		p.Next = strconv.Itoa(end)
	}
	return p, nil
}
