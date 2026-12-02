package botbin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"lolo.local/ai-worker/internal/meter"
	"lolo.local/ai-worker/internal/release"
	v1 "lolo.local/contracts/v1"
	"net/http"
	"strings"
)

type Revision struct {
	URL       string `json:"viewer_url"`
	Version   string `json:"revision"`
	ExpiresAt string `json:"expires_at"`
	Source    string `json:"-"`
}

func (c *PageClient) Revision(ctx context.Context, link, action, rev, source, draft string) (Revision, error) {
	var out Revision
	if c == nil || c.token == "" || len(c.key) != 64 || !v1.PageURL(link) {
		return out, errors.New("invalid_page")
	}
	method := "POST"
	path := c.endpoint + "/" + strings.TrimPrefix(link, "https://botbin.net/site/")
	switch action {
	case "open":
		method = "GET"
	case "preview":
	case "commit":
		if !v1.PageURL(draft) {
			return out, errors.New("invalid_draft")
		}
		path += "/commit/" + strings.TrimPrefix(draft, "https://botbin.net/site/")
	default:
		return out, errors.New("invalid_action")
	}
	req, e := http.NewRequestWithContext(ctx, method, path, strings.NewReader(source))
	if e != nil {
		return out, e
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("X-Lolo-Publisher", c.key)
	req.Header.Set("User-Agent", release.UserAgent)
	// Request the original representation so the CDN preserves the strong If-Match validator.
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Content-Type", "text/html; charset=utf-8")
	if rev != "" {
		req.Header.Set("If-Match", rev)
	}
	finish, e := meter.Begin(ctx, "botbin.page")
	if e != nil {
		return out, e
	}
	event := v1.MeterEvent{Status: "unknown"}
	defer func() { finish(event) }()
	resp, e := c.http.Do(req)
	if e != nil {
		return out, errors.New("page_service_unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 409 {
		return out, errors.New("page_revision_conflict")
	}
	if resp.StatusCode != 200 {
		return out, errors.New("page_revision_unavailable")
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if e != nil || len(b) > 2<<20 {
		return out, errors.New("page_source_too_large")
	}
	if action == "open" {
		out = Revision{URL: link, Source: string(b), Version: resp.Header.Get("ETag")}
	} else if json.Unmarshal(b, &out) != nil || !v1.PageURL(out.URL) || action == "commit" && out.URL != link {
		return Revision{}, errors.New("invalid_page_receipt")
	}
	if out.Version == "" {
		return Revision{}, errors.New("missing_page_revision")
	}
	event.Status = "measured"
	event.Units = int64(len(b) + len(source))
	return out, nil
}
