package botbin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/html"
	"lolo.local/ai-worker/internal/features/publicweb"
	"lolo.local/ai-worker/internal/meter"
	"lolo.local/ai-worker/internal/release"
	v1 "lolo.local/contracts/v1"
)

type PageClient struct {
	token, key, endpoint string
	http                 *http.Client
	fetch                func(context.Context, string, int64) (publicweb.File, error)
}

func NewPages(token, key string) *PageClient {
	return &PageClient{token: token, key: key, endpoint: "https://botbin.net/api/lolo/pages",
		http:  &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		fetch: publicweb.FetchHTTPS,
	}
}

func linkedCode(n *html.Node) string {
	if n.Type != html.ElementNode || (n.Data != "script" && n.Data != "link") {
		return ""
	}
	var src, href, rel string
	for _, a := range n.Attr {
		if a.Namespace != "" {
			continue
		}
		switch a.Key {
		case "src":
			src = a.Val
		case "href":
			href = a.Val
		case "rel":
			rel = a.Val
		}
	}
	if n.Data == "script" {
		return src
	}
	if slices.Contains(strings.Fields(strings.ToLower(rel)), "stylesheet") {
		return href
	}
	return ""
}

func (c *PageClient) Publish(ctx context.Context, document, tier string) (string, error) {
	if c == nil || c.token == "" || len(c.key) != 64 {
		return "", errors.New("page_publisher_unavailable")
	}
	if tier == "browser" {
		if strings.TrimSpace(document) == "" {
			return "", errors.New("invalid_page_html")
		}
		return c.send(ctx, strings.NewReader(document), "text/html; charset=utf-8", int64(len(document)))
	}
	source, remaining := 64<<10, int64(1<<20)
	switch tier {
	case "standard":
	case "extended":
		source, remaining = 512<<10, 4<<20
	default:
		return "", errors.New("unknown_page_tier")
	}
	if len(document) > source {
		return "", errors.New("page_source_too_large")
	}
	root, err := html.Parse(strings.NewReader(document))
	if err != nil || strings.TrimSpace(document) == "" {
		return "", errors.New("invalid_page_html")
	}
	assets := map[string][]byte{}
	size := int64(len(document))
	for n := range root.Descendants() {
		raw := linkedCode(n)
		if raw == "" || assets[raw] != nil {
			continue
		}
		u, err := publicweb.Parse(raw)
		if err != nil || u.Scheme != "https" {
			return "", errors.New("page_dependency_requires_public_https")
		}
		if len(assets) >= 64 || remaining == 0 {
			return "", errors.New("page_dependency_budget_exceeded")
		}
		file, err := c.fetch(ctx, raw, remaining)
		if err != nil {
			if errors.Is(err, publicweb.ErrTooLarge) {
				return "", errors.New("page_dependency_budget_exceeded")
			}
			return "", errors.New("page_dependency_unavailable")
		}
		count := int64(len(file.Bytes))
		if count == 0 || count > remaining {
			return "", errors.New("page_dependency_budget_exceeded")
		}
		assets[raw] = file.Bytes
		remaining -= count
		size += count
	}
	payload, err := json.Marshal(struct {
		HTML   string            `json:"html"`
		Tier   string            `json:"tier"`
		Assets map[string][]byte `json:"assets"`
	}{document, tier, assets})
	if err != nil {
		return "", errors.New("invalid_page_html")
	}
	return c.send(ctx, bytes.NewReader(payload), "application/json", size)
}
func (c *PageClient) send(ctx context.Context, body io.Reader, contentType string, size int64) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, body)
	if err != nil {
		return "", errors.New("page_publisher_unavailable")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("X-Lolo-Publisher", c.key)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("User-Agent", release.UserAgent)
	finish, err := meter.Begin(ctx, "botbin.page")
	if err != nil {
		return "", err
	}
	event := v1.MeterEvent{Status: "unknown"}
	defer func() { finish(event) }()
	res, err := c.http.Do(req)
	if err != nil {
		return "", errors.New("page_publisher_unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode/100 == 4 {
		event.Status = "rejected"
	}
	switch res.StatusCode {
	case http.StatusCreated:
		event.Status = "measured"
		event.Units = size
	case http.StatusRequestEntityTooLarge:
		return "", errors.New("page_budget_exceeded")
	case http.StatusBadRequest:
		return "", errors.New("invalid_page_document_or_dependencies")
	default:
		return "", errors.New("page_publish_failed")
	}
	var receipt struct {
		URL string `json:"viewer_url"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 32768)).Decode(&receipt) != nil || !v1.PageURL(receipt.URL) {
		return "", errors.New("invalid_page_receipt")
	}
	return receipt.URL, nil
}
