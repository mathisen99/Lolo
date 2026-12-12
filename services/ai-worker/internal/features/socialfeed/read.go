// Package socialfeed reads public author timelines from keyless public services.
package socialfeed

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	v1 "lolo.local/contracts/v1"
)

var client = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

type provider struct {
	client *http.Client
}

func Fetch(ctx context.Context, a v1.SocialAccount, q v1.FeedFetch) v1.FeedSnapshot {
	return (provider{client: client}).fetch(ctx, a, q)
}

type failure struct {
	code       string
	retry      int64
	httpStatus int
}

func (f failure) Error() string { return f.code }

func (p provider) fetch(ctx context.Context, a v1.SocialAccount, q v1.FeedFetch) v1.FeedSnapshot {
	var snap v1.FeedSnapshot
	var err error
	switch a.Platform {
	case "x":
		snap, err = p.x(ctx, a, q.Limit)
	case "bluesky":
		snap, err = p.bluesky(ctx, a, q.Limit)
	default:
		err = failure{code: "invalid_feed"}
	}
	if err != nil {
		f := failure{code: "feed_unavailable"}
		var specific failure
		if errors.As(err, &specific) {
			f = specific
		}
		return v1.FeedSnapshot{Failure: f.code, RetryAfter: f.retry}
	}
	return snap
}

func (p provider) get(ctx context.Context, endpoint string, params url.Values, out any) error {
	if len(params) > 0 {
		endpoint += "?" + params.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		wait, _ := strconv.ParseInt(resp.Header.Get("Retry-After"), 10, 32)
		if end, e := http.ParseTime(resp.Header.Get("Retry-After")); e == nil {
			wait = max(wait, int64(time.Until(end).Seconds())+1)
		}
		f := failure{code: "feed_unavailable", retry: max(0, wait), httpStatus: resp.StatusCode}
		switch resp.StatusCode {
		case http.StatusTooManyRequests:
			if reset, e := strconv.ParseInt(resp.Header.Get("x-rate-limit-reset"), 10, 64); e == nil {
				wait = max(wait, reset-time.Now().Unix())
			}
			f.code, f.retry = "social_rate_limited", max(60, wait)
		case 400, 404, 410:
			f.code = "social_account_unavailable"
		}
		return f
	}
	const maxBytes = 2 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil || len(body) > maxBytes {
		return failure{code: "invalid_feed"}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return failure{code: "invalid_feed"}
	}
	return nil
}

// Split clean post text across the IRC excerpt and the remaining searchable text.
func post(id, link, raw string, date time.Time, pos int) v1.FeedItem {
	text := strings.Join(strings.FieldsFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }), " ")
	cut := func(s string, n int) int {
		n = min(n, len(s))
		for n < len(s) && !utf8.RuneStart(s[n]) {
			n--
		}
		return n
	}
	end := cut(text, 240)
	if end < len(text) {
		if space := strings.LastIndexByte(text[:end], ' '); space > 120 {
			end = space
		}
	}
	rest := strings.TrimSpace(text[end:])
	return v1.FeedItem{ID: id, URL: link, Title: text[:end], Summary: rest[:cut(rest, 1500)], Published: date.Unix(), Position: pos}
}
