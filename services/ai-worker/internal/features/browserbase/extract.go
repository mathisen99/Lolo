package browserbase

import (
	"golang.org/x/net/html"
	"lolo.local/ai-worker/internal/features/publicweb"
	"net/url"
	"slices"
	"strings"
)

func extract(raw string, base *url.URL) (string, bool) {
	root, err := html.Parse(strings.NewReader(raw))
	if err != nil {
		return "", false
	}
	var main, article *html.Node
	script := false
	var find func(*html.Node)
	find = func(n *html.Node) {
		switch n.Data {
		case "main":
			if main == nil {
				main = n
			}
		case "article":
			if article == nil {
				article = n
			}
		case "script":
			script = true
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			find(c)
		}
	}
	find(root)
	if main != nil {
		root = main
	} else if article != nil {
		root = article
	}
	var b strings.Builder
	var walk func(*html.Node, bool)
	walk = func(n *html.Node, pre bool) {
		if n.Type == html.TextNode {
			if pre {
				b.WriteString(n.Data)
			} else {
				b.WriteString(strings.Join(strings.Fields(n.Data), " "))
				b.WriteByte(' ')
			}
			return
		}
		for _, a := range n.Attr {
			if a.Key == "id" && len(a.Val) <= 128 {
				b.WriteString("\n[#" + a.Val + "] ")
			}
		}
		switch n.Data {
		case "head", "style", "script", "nav", "footer", "noscript", "template", "svg", "form":
			return
		case "br", "p", "div", "li", "section":
			b.WriteByte('\n')
		case "h1", "h2", "h3", "h4", "h5", "h6":
			b.WriteString("\n" + strings.Repeat("#", int(n.Data[1]-'0')) + " ")
		case "pre":
			pre = true
			b.WriteString("\n~~~\n")
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, pre)
		}
		switch n.Data {
		case "a":
			for _, attr := range n.Attr {
				if attr.Key == "href" {
					u, e := base.Parse(attr.Val)
					if e == nil && (u.Scheme == "http" || u.Scheme == "https") {
						b.WriteString(" (" + u.String() + ") ")
					}
				}
			}
		case "pre":
			b.WriteString("\n~~~\n")
		case "p", "li", "h1", "h2", "h3", "h4", "h5", "h6":
			b.WriteByte('\n')
		}
	}
	walk(root, false)
	out := strings.TrimSpace(b.String())
	return out, script && len(strings.Fields(out)) < 12
}

// Keep only declared asset origins. DNS validation happens when opening the browser.
func assetOrigins(raw string, base *url.URL) []string {
	seen := map[string]bool{base.Hostname(): true}
	var origins []string
	t := html.NewTokenizer(strings.NewReader(raw))
	for len(origins) < 11 {
		kind := t.Next()
		if kind == html.ErrorToken {
			break
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		tag := t.Token()
		key := "src"
		switch tag.Data {
		case "script", "img", "source":
		case "link":
			asset := false
			for _, a := range tag.Attr {
				if a.Key == "rel" {
					rels := strings.Fields(strings.ToLower(a.Val))
					asset = slices.Contains(rels, "stylesheet") || slices.Contains(rels, "preload") || slices.Contains(rels, "modulepreload") || slices.Contains(rels, "icon")
				}
			}
			if !asset {
				continue
			}
			key = "href"
		default:
			continue
		}
		for _, a := range tag.Attr {
			if a.Key != key {
				continue
			}
			u, e := base.Parse(a.Val)
			if e != nil || seen[u.Hostname()] {
				continue
			}
			if _, e = publicweb.Parse(u.String()); e != nil {
				continue
			}
			origins = append(origins, u.Scheme+"://"+u.Host)
			seen[u.Hostname()] = true
		}
	}
	return origins
}
