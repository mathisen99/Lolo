package publicweb

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

const sampleBytes = 8192

type Sample struct {
	URL         string `json:"url"`
	Type        string `json:"content_type,omitempty"`
	Encoding    string `json:"content_encoding,omitempty"`
	Total       *int64 `json:"representation_bytes,omitempty"`
	DisplaySize string `json:"representation_size,omitempty"`
	Offset      int64  `json:"byte_offset"`
	Read        int    `json:"sample_bytes"`
	Text        string `json:"text,omitempty"`
	Partial     bool   `json:"partial,omitempty"`
	Next        string `json:"next_cursor,omitempty"`
}

// Inspect returns selected public response metadata and optionally one bounded
// text window. Every connection and redirect uses Fetch's public-only transport.
func Inspect(ctx context.Context, raw string, metadata bool, cursor string) (Sample, error) {
	out, err := sample(ctx, client, raw, metadata, cursor)
	if out.Total != nil && *out.Total >= 1000 {
		n := float64(*out.Total)
		for _, unit := range []string{"kB", "MB", "GB", "TB", "PB", "EB"} {
			n /= 1000
			if n < 1000 {
				out.DisplaySize = fmt.Sprintf("%.2f %s", n, unit)
				break
			}
		}
	}
	return out, err
}

func sample(ctx context.Context, httpClient *http.Client, raw string, metadata bool, cursor string) (Sample, error) {
	u, err := Parse(raw)
	if err != nil {
		return Sample{}, err
	}
	var start int64
	if cursor != "" {
		start, err = strconv.ParseInt(cursor, 10, 64)
		if err != nil || start < 0 || start > math.MaxInt64-sampleBytes || metadata {
			return Sample{}, errors.New("invalid_cursor")
		}
	}
	request := func(method string, n int64) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
		if err != nil {
			return nil, ErrURL
		}
		req.Header.Set("Accept-Encoding", "identity")
		req.Header.Set("User-Agent", "Lolo public resource reader")
		if method == http.MethodGet {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, start+n-1))
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			return nil, errors.New("file_unavailable")
		}
		return resp, nil
	}
	info := func(resp *http.Response) Sample {
		media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		out := Sample{URL: raw, Type: media, Encoding: resp.Header.Get("Content-Encoding"), Offset: start}
		if resp.StatusCode == http.StatusOK && resp.ContentLength >= 0 {
			n := resp.ContentLength
			out.Total = &n
		}
		return out
	}
	size := int64(sampleBytes)
	if metadata {
		head, err := request(http.MethodHead, 0)
		if err != nil {
			return Sample{}, err
		}
		head.Body.Close()
		out := info(head)
		if out.Total != nil {
			return out, nil
		}
		// A GET is allowed when HEAD lacks a length or the origin does not implement HEAD.
		if head.StatusCode/100 != 2 && head.StatusCode != 405 && head.StatusCode != 501 {
			return Sample{}, sampleError(head.StatusCode)
		}
		size = 1
	}
	resp, err := request(http.MethodGet, size)
	if err != nil {
		return Sample{}, err
	}
	defer resp.Body.Close()
	out := info(resp)
	switch resp.StatusCode {
	case http.StatusPartialContent:
		unit, interval, ok := strings.Cut(resp.Header.Get("Content-Range"), " ")
		span, total, _ := strings.Cut(interval, "/")
		lo, hi, split := strings.Cut(span, "-")
		from, e1 := strconv.ParseInt(lo, 10, 64)
		to, e2 := strconv.ParseInt(hi, 10, 64)
		if !ok || unit != "bytes" || !split || e1 != nil || e2 != nil || from != start || to < from || to >= start+size {
			return Sample{}, errors.New("invalid_content_range")
		}
		size = to - from + 1
		if total != "*" {
			n, err := strconv.ParseInt(total, 10, 64)
			if err != nil || n <= to {
				return Sample{}, errors.New("invalid_content_range")
			}
			out.Total = &n
		}
	case http.StatusOK:
		if start != 0 {
			return Sample{}, errors.New("range_not_supported")
		}
	case http.StatusRequestedRangeNotSatisfiable:
		if start == 0 && resp.Header.Get("Content-Range") == "bytes */0" {
			n := int64(0)
			out.Total = &n
			return out, nil
		}
		return Sample{}, errors.New("range_out_of_bounds")
	default:
		return Sample{}, sampleError(resp.StatusCode)
	}
	if metadata {
		return out, nil
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, size+1))
	if err != nil || resp.StatusCode == 206 && int64(len(b)) != size {
		return Sample{}, errors.New("file_unreadable")
	}
	more := int64(len(b)) > size
	if more {
		b = b[:size]
	}
	out.Read = len(b)
	if out.Total == nil && resp.StatusCode == 200 && !more {
		n := int64(len(b))
		out.Total = &n
	}
	if out.Type == "" || out.Type == "application/octet-stream" {
		out.Type, _, _ = mime.ParseMediaType(http.DetectContentType(b))
	}
	out.Partial = start > 0 || more || out.Total != nil && start+int64(out.Read) < *out.Total || resp.StatusCode == 206 && out.Total == nil
	if out.Encoding != "" && out.Encoding != "identity" || !(strings.HasPrefix(out.Type, "text/") || strings.Contains(out.Type, "json") || strings.Contains(out.Type, "xml") || out.Type == "application/javascript") {
		return out, nil
	}
	out.Text = strings.ToValidUTF8(string(b), "�")
	if out.Read > 0 && resp.StatusCode == 206 && (out.Total == nil || start+int64(out.Read) < *out.Total) {
		out.Next = strconv.FormatInt(start+int64(out.Read), 10)
	}
	return out, nil
}

func sampleError(status int) error {
	switch status {
	case 401, 403:
		return errors.New("page_access_denied")
	case 404, 410:
		return errors.New("page_not_found")
	case 429:
		return errors.New("page_rate_limited")
	default:
		return errors.New("file_unavailable")
	}
}
