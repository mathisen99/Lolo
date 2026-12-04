package unixhttp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
)

var ErrEndpointMissing = errors.New("service endpoint unavailable")

type Client struct{ http *http.Client }

func New(path string) *Client {
	d := net.Dialer{}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return d.DialContext(ctx, "unix", path) }}
	return &Client{http: &http.Client{Transport: transport}}
}
func (c *Client) Post(ctx context.Context, path string, in, out any) error {
	return c.Stream(ctx, path, in, func(decoder *json.Decoder) error {
		return decoder.Decode(out)
	})
}

// PostLimit permits a larger bounded JSON result for endpoints that return a full feed.
func (c *Client) PostLimit(ctx context.Context, path string, in, out any, limit int64) error {
	return c.stream(ctx, path, in, limit, func(d *json.Decoder) error { return d.Decode(out) })
}

// Stream reads a bounded sequence of JSON events from a long-lived service request.
func (c *Client) Stream(ctx context.Context, path string, in any, consume func(*json.Decoder) error) error {
	return c.stream(ctx, path, in, 128<<10, consume)
}
func (c *Client) stream(ctx context.Context, path string, in any, limit int64, consume func(*json.Decoder) error) error {
	resp, err := c.post(ctx, path, in)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return consume(json.NewDecoder(io.LimitReader(resp.Body, limit)))
}

// StreamLines reads NDJSON until consume reports a terminal event. Each line is
// bounded independently so long-running jobs can keep reporting their stages.
func (c *Client) StreamLines(ctx context.Context, path string, in any, consume func([]byte) (bool, error)) error {
	resp, err := c.post(ctx, path, in)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	lines := bufio.NewScanner(resp.Body)
	for lines.Scan() {
		done, err := consume(lines.Bytes())
		if err != nil || done {
			return err
		}
	}
	if err := lines.Err(); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}

func (c *Client) post(ctx context.Context, path string, in any) (*http.Response, error) {
	data, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "http://localhost"+path, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, errors.New("service unavailable")
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, ErrEndpointMissing
		}
		return nil, errors.New("service request failed")
	}
	return resp, nil
}
