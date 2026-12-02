package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"lolo.local/ai-worker/internal/meter"
	"lolo.local/ai-worker/internal/release"
	v1 "lolo.local/contracts/v1"
)

type Client struct {
	key      string
	endpoint string
	http     *http.Client
	mu       sync.Mutex
	searches map[string]Page
}

func New(key string) *Client {
	if key == "" {
		return nil
	}
	return &Client{key: key, endpoint: "https://youtube.googleapis.com/youtube/v3/", http: &http.Client{
		Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, searches: make(map[string]Page)}
}

func (c *Client) Read(ctx context.Context, r Request) (Page, error) {
	if c == nil {
		return Page{}, errors.New("youtube_unconfigured")
	}
	query := r.params.Encode()
	if r.resource == "search" {
		c.mu.Lock()
		page, ok := c.searches[query]
		c.mu.Unlock()
		if ok && time.Since(page.FetchedAt) < 2*time.Minute {
			return page, nil
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+r.resource+"?"+query, nil)
	if err != nil {
		return Page{}, errArgs
	}
	req.Header.Set("X-Goog-Api-Key", c.key)
	req.Header.Set("User-Agent", release.UserAgent)
	req.Header.Set("Accept", "application/json")
	finish, err := meter.Begin(ctx, "youtube."+r.resource)
	if err != nil {
		return Page{}, err
	}
	event := v1.MeterEvent{Status: "unknown"}
	defer func() { finish(event) }()
	res, err := c.http.Do(req)
	if err != nil {
		return Page{}, errors.New("youtube_unavailable")
	}
	defer res.Body.Close()
	// Units count actual HTTP requests, independently of OpenAI token charges.
	event.Units = 1
	if res.StatusCode != http.StatusOK {
		if res.StatusCode/100 == 4 {
			event.Status = "rejected"
		}
		return Page{}, apiError(res)
	}
	const maxBytes = 512 << 10
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	var p Page
	if err != nil || len(body) > maxBytes || json.Unmarshal(body, &p) != nil || p.Items == nil {
		return Page{}, errors.New("youtube_invalid_response")
	}
	event.Status = "measured"
	p.FetchedAt = time.Now().UTC()
	project(r, p)
	if r.resource == "search" {
		c.mu.Lock()
		for k, old := range c.searches {
			if p.FetchedAt.Sub(old.FetchedAt) >= 2*time.Minute {
				delete(c.searches, k)
			}
		}
		if len(c.searches) < 64 {
			c.searches[query] = p
		}
		c.mu.Unlock()
	}
	return p, nil
}

func apiError(res *http.Response) error {
	var payload struct {
		Error struct {
			Errors  []struct{ Reason string }
			Details []struct{ Reason string }
		}
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, 16<<10)).Decode(&payload)
	for _, e := range append(payload.Error.Errors, payload.Error.Details...) {
		switch e.Reason {
		case "commentsDisabled":
			return errors.New("youtube_comments_disabled")
		case "quotaExceeded", "dailyLimitExceeded", "rateLimitExceeded", "userRateLimitExceeded", "RATE_LIMIT_EXCEEDED":
			return errors.New("youtube_quota_or_rate_limit")
		case "videoNotFound", "playlistNotFound", "channelNotFound", "commentNotFound":
			return errors.New("youtube_not_found")
		case "invalidPageToken":
			return errors.New("youtube_invalid_page_token")
		case "keyInvalid", "accessNotConfigured", "API_KEY_INVALID", "API_KEY_SERVICE_BLOCKED", "API_KEY_IP_ADDRESS_BLOCKED", "SERVICE_DISABLED":
			return errors.New("youtube_key_or_api_restriction")
		}
	}
	switch res.StatusCode {
	case 400:
		return errArgs
	case 401, 403:
		return errors.New("youtube_access_denied")
	case 404:
		return errors.New("youtube_not_found")
	case 429:
		return errors.New("youtube_quota_or_rate_limit")
	default:
		return errors.New("youtube_unavailable")
	}
}
