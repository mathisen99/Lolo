package browserbase

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"lolo.local/ai-worker/internal/features/publicweb"
	"lolo.local/ai-worker/internal/meter"
	v1 "lolo.local/contracts/v1"
	"net/http"
	"net/url"

	"strings"
	"sync"
	"time"
)

type Client struct {
	key, endpoint string
	http          *http.Client
}

func New(key string) *Client {
	return &Client{key, "https://api.browserbase.com/v1", &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// WithPageReads shares validated asset hosts within one model request only.
type pageReadsKey struct{}

func WithPageReads(ctx context.Context) context.Context {
	ctx = context.WithValue(ctx, documentsKey{}, &documents{pages: map[string]Page{}})
	return context.WithValue(ctx, pageReadsKey{}, new(sync.Map))
}

type Page struct {
	source            string
	Next              string `json:"next_cursor,omitempty"`
	Found             *bool  `json:"found,omitempty"`
	SourceIncomplete  bool   `json:"source_incomplete,omitempty"`
	MayNeedJavaScript bool   `json:"may_need_javascript,omitempty"`
	URL               string `json:"url"`
	Text              string `json:"text"`
	Truncated         bool   `json:"truncated,omitempty"`
}

var errURL = publicweb.ErrURL
var public = publicweb.Validate

func (c *Client) post(ctx context.Context, path string, in, out any) error {
	if c.key == "" {
		return errors.New("browser_unconfigured")
	}
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.endpoint+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-BB-API-Key", c.key)
	var receipt v1.MeterEvent
	if path == "/fetch" {
		finish, err := meter.Begin(ctx, "browserbase.fetch")
		if err != nil {
			return err
		}
		receipt.Status = "unknown"
		defer func() { finish(receipt) }()
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return errors.New("browser_unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 == 2 {
		receipt.Status = "measured"
		receipt.Units = 1
	} else if resp.StatusCode/100 == 4 {
		receipt.Status = "rejected"
	}
	if resp.StatusCode/100 != 2 {
		switch resp.StatusCode {
		case 401, 403:
			return errors.New("browser_auth")
		case 429:
			return errors.New("browser_rate_limit")
		case 504:
			return errors.New("browser_timeout")
		default:
			return errors.New("browser_rejected")
		}
	}
	if out == nil {
		return nil
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 3<<20)).Decode(out); err != nil {
		return errors.New("page_too_large_or_unreadable")
	}
	return nil
}

type Authorize func(operation, url string) error

func (c *Client) Read(ctx context.Context, raw, mode string, authorize Authorize) (Page, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	for hop := 0; hop <= 4; hop++ {
		u, err := public(ctx, raw)
		if err != nil {
			return Page{}, err
		}
		if mode == "render" {
			if err = authorize("rendered", raw); err != nil {
				return Page{}, err
			}
			return c.render(ctx, u, allowedHosts(ctx, u))
		}
		if err = authorize("basic", raw); err != nil {
			return Page{}, err
		}
		var f struct {
			Truncated                      bool
			StatusCode                     int
			Headers                        map[string]string
			Content, ContentType, Encoding string
		}
		err = c.post(ctx, "/fetch", map[string]any{"url": raw, "allowRedirects": false}, &f)
		if err != nil {
			return Page{}, err
		}
		if f.StatusCode >= 300 && f.StatusCode < 400 {
			location := f.Headers["location"]
			if location == "" {
				location = f.Headers["Location"]
			}
			next, err := u.Parse(location)
			if err != nil || location == "" {
				return Page{}, errURL
			}
			raw = next.String()
			continue
		}
		if err := pageStatus(f.StatusCode); err != nil {
			return Page{}, err
		}
		mime := strings.ToLower(f.ContentType)
		if mime == "" {
			mime = strings.ToLower(f.Headers["content-type"])
		}
		if strings.Contains(mime, "html") {
			text, dynamic := extract(f.Content, u)
			page := clipped(raw, text)
			page.SourceIncomplete = page.SourceIncomplete || f.Truncated
			page.Truncated = page.Truncated || f.Truncated
			page.MayNeedJavaScript = dynamic
			if reads, ok := ctx.Value(pageReadsKey{}).(*sync.Map); ok {
				reads.Store(u.String(), assetOrigins(f.Content, u))
			}
			return page, nil
		}
		if !strings.HasPrefix(mime, "text/") && !strings.Contains(mime, "json") && !strings.Contains(mime, "xml") {
			return Page{}, errors.New("unsupported_content")
		}
		page := clipped(raw, f.Content)
		page.SourceIncomplete = page.SourceIncomplete || f.Truncated
		page.Truncated = page.Truncated || f.Truncated
		return page, nil
	}
	return Page{}, errors.New("redirect_limit")
}

func pageStatus(status int) error {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusUnavailableForLegalReasons:
		return errors.New("page_access_denied")
	case http.StatusNotFound, http.StatusGone:
		return errors.New("page_not_found")
	case http.StatusTooManyRequests:
		return errors.New("page_rate_limited")
	}
	if status/100 != 2 {
		return errors.New("page_unavailable")
	}
	return nil
}

func clipped(url, text string) Page {
	r := []rune(strings.TrimSpace(text))
	return Page{URL: url, source: string(r[:min(len(r), 160000)]), SourceIncomplete: len(r) > 160000, Text: string(r[:min(len(r), 6000)]), Truncated: len(r) > 6000}
}

func allowedHosts(ctx context.Context, u *url.URL) []string {
	hosts := []string{u.Hostname()}
	key := *u
	key.Fragment, key.RawFragment = "", ""
	if reads, ok := ctx.Value(pageReadsKey{}).(*sync.Map); ok {
		if saved, found := reads.Load(key.String()); found {
			for _, raw := range saved.([]string) {
				if origin, err := public(ctx, raw); err == nil {
					hosts = append(hosts, origin.Hostname())
				}
			}
		}
	}
	return hosts
}
