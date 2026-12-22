// Package publicweb reads bounded public URLs without giving a remote file access to local services.
package publicweb

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

var ErrURL = errors.New("unsafe_url")
var ErrTooLarge = errors.New("file_too_large")
var excluded = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
}
var globalIPv6 = netip.MustParsePrefix("2000::/3")

func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" || (ip.Is6() && !globalIPv6.Contains(ip)) {
		return false
	}
	for _, block := range excluded {
		if block.Contains(ip) {
			return false
		}
	}
	return true
}
func Parse(raw string) (*url.URL, error) {
	if len(raw) > 2048 || strings.Contains(raw, "\\") {
		return nil, ErrURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || strings.HasSuffix(u.Host, ":") || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") || (u.Port() != "" && u.Port() != "80" && u.Port() != "443") {
		return nil, ErrURL
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if !strings.ContainsAny(host, ".:") || strings.Contains(host, "%") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".localhost") {
		return nil, ErrURL
	}
	if ip, err := netip.ParseAddr(host); err == nil && !publicIP(ip) {
		return nil, ErrURL
	}
	return u, nil
}
func addresses(ctx context.Context, host string) ([]netip.Addr, error) {
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return nil, ErrURL
	}
	for _, ip := range ips {
		if !publicIP(ip) {
			return nil, ErrURL
		}
	}
	return ips, nil
}

// Validate is for providers which fetch their own URLs. Local reads use a pinned dial.
func Validate(ctx context.Context, raw string) (*url.URL, error) {
	u, err := Parse(raw)
	if err != nil {
		return nil, err
	}
	_, err = addresses(ctx, u.Hostname())
	return u, err
}
func dial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, ErrURL
	}
	ips, err := addresses(ctx, host)
	if err != nil {
		return nil, err
	}
	d := net.Dialer{Timeout: 4 * time.Second}
	for _, ip := range ips {
		conn, e := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if e == nil {
			return conn, nil
		}
		err = e
	}
	return nil, err
}

var client = &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{DialContext: dial, MaxResponseHeaderBytes: 32 << 10, IdleConnTimeout: 20 * time.Second}, CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if len(via) > 3 {
		return errors.New("redirect_limit")
	}
	// A redirect should not forward a signed source URL or feed validators.
	req.Header.Del("Referer")
	if len(via) > 0 {
		prev := via[len(via)-1].URL
		if prev.Scheme == "https" && req.URL.Scheme != "https" {
			return ErrURL
		}
		origin := via[0].URL
		if origin.Scheme != req.URL.Scheme || !strings.EqualFold(origin.Host, req.URL.Host) {
			req.Header.Del("If-None-Match")
			req.Header.Del("If-Modified-Since")
		}
	}
	_, err := Parse(req.URL.String())
	return err
}}

type File struct {
	Bytes      []byte
	Type, Path string
}

func Fetch(ctx context.Context, raw string, limit int64) (File, error) {
	return fetch(ctx, raw, limit, client)
}

// FetchHTTPS keeps code dependencies on HTTPS across redirects.
func FetchHTTPS(ctx context.Context, raw string, limit int64) (File, error) {
	if u, err := Parse(raw); err != nil || u.Scheme != "https" {
		return File{}, ErrURL
	}
	secure := *client
	secure.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return ErrURL
		}
		return client.CheckRedirect(req, via)
	}
	return fetch(ctx, raw, limit, &secure)
}

// UploadHTTPS sends a file to a public HTTPS upload URL issued by a provider.
// The signed URL and request body must stay with the destination that issued them.
func UploadHTTPS(ctx context.Context, method, raw, media string, body io.Reader) error {
	u, err := Parse(raw)
	if err != nil || u.Scheme != "https" {
		return ErrURL
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return ErrURL
	}
	req.Header.Set("Content-Type", media)
	secure := *client
	secure.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := secure.Do(req)
	if err != nil {
		return errors.New("file_upload_unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return errors.New("file_upload_rejected")
	}
	return nil
}

func fetch(ctx context.Context, raw string, limit int64, httpClient *http.Client) (File, error) {
	u, err := Parse(raw)
	if err != nil {
		return File{}, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return File{}, ErrURL
	}
	req.Header.Set("User-Agent", "Lolo attachment reader")
	resp, err := httpClient.Do(req)
	if err != nil {
		return File{}, errors.New("file_unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return File{}, errors.New("file_unavailable")
	}
	if resp.ContentLength > limit {
		return File{}, ErrTooLarge
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(b) == 0 {
		return File{}, errors.New("file_unreadable")
	}
	if int64(len(b)) > limit {
		return File{}, ErrTooLarge
	}
	return File{b, resp.Header.Get("Content-Type"), resp.Request.URL.Path}, nil
}
