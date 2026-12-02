package publicweb

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"
)

type ConditionalFile struct {
	Bytes               []byte
	URL, ETag, Modified string
	Unchanged           bool
	RetryAfter          int64
}

// ConditionalGet uses the same redirect checks and public-address-pinned
// transport as other public reads. Validators are scoped to this source.
func ConditionalGet(ctx context.Context, raw, etag, modified string, limit int64) (ConditionalFile, error) {
	return conditionalGet(ctx, raw, etag, modified, limit, client)
}
func conditionalGet(ctx context.Context, raw, etag, modified string, limit int64, httpClient *http.Client) (ConditionalFile, error) {
	var out ConditionalFile
	u, err := Parse(raw)
	if err != nil {
		return out, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return out, err
	}
	req.Header.Set("User-Agent", "Lolo public feed reader")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if modified != "" {
		req.Header.Set("If-Modified-Since", modified)
	}
	r, err := httpClient.Do(req)
	if err != nil {
		return out, errors.New("feed_unavailable")
	}
	defer r.Body.Close()
	out.URL = r.Request.URL.String()
	out.ETag = r.Header.Get("ETag")
	out.Modified = r.Header.Get("Last-Modified")
	if len(out.ETag) > 512 {
		out.ETag = ""
	}
	if len(out.Modified) > 128 {
		out.Modified = ""
	}
	if value := r.Header.Get("Retry-After"); value != "" {
		if seconds, e := strconv.ParseInt(value, 10, 32); e == nil {
			out.RetryAfter = max(0, seconds)
		} else if date, e := http.ParseTime(value); e == nil {
			out.RetryAfter = max(0, int64(time.Until(date).Seconds())+1)
		}
	}
	if r.StatusCode == 304 && (etag != "" || modified != "") {
		out.Unchanged = true
		return out, nil
	}
	if r.StatusCode != 200 {
		return out, errors.New("feed_unavailable")
	}
	if r.ContentLength > limit {
		return out, ErrTooLarge
	}
	out.Bytes, err = io.ReadAll(io.LimitReader(r.Body, limit+1))
	if int64(len(out.Bytes)) > limit {
		return out, ErrTooLarge
	}
	return out, err
}
