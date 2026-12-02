package publicweb

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (fn roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestBoundedDirectReads(t *testing.T) {
	for _, tc := range []struct {
		name               string
		meta               bool
		cursor             string
		headStatus, status int
		length             int64
		cr, body           string
		wantTotal          int64
		next, fail         string
	}{
		{"head", true, "", 200, 0, 21723356, "", "", 21723356, "", ""},
		{"head unsupported", true, "", 405, 206, 1, "bytes 0-0/21723356", "x", 21723356, "", ""},
		{"head forbidden", true, "", 403, 0, -1, "", "", -1, "", "page_access_denied"},
		{"unknown total", true, "", 200, 200, -1, "", "", -1, "", ""},
		{"range", false, "8", 0, 206, 4, "bytes 8-11/13", "data", 13, "12", ""},
		{"range final", false, "8", 0, 206, 4, "bytes 8-11/12", "data", 12, "", ""},
		{"invalid range", false, "8", 0, 206, 4, "bytes 0-3/10", "data", -1, "", "invalid_content_range"},
		{"range too short", false, "8", 0, 206, 4, "bytes 8-11/12", "xx", -1, "", "file_unreadable"},
		{"range ignored", false, "9", 0, 200, -1, "", "data", -1, "", "range_not_supported"},
		{"whole chunked", false, "", 0, 200, -1, "", "data", 4, "", ""},
		{"open ended chunked", false, "", 0, 200, -1, "", strings.Repeat("x", 9000), -1, "", ""},
		{"empty", false, "", 0, 416, -1, "bytes */0", "", 0, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var methods []string
			c := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				methods = append(methods, r.Method)
				if r.Header.Get("Accept-Encoding") != "identity" {
					t.Fatal("encoding")
				}
				code, n := tc.status, tc.length
				body := tc.body
				if r.Method == "HEAD" {
					code = tc.headStatus
					body = ""
				}
				if r.Method == "GET" && r.Header.Get("Range") == "" {
					t.Fatal("unbounded GET")
				}
				return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {"application/json"}, "Content-Range": {tc.cr}}, ContentLength: n, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})}
			data, err := sample(t.Context(), c, "https://feed.example/archive", tc.meta, tc.cursor)
			if tc.fail != "" {
				if err == nil || err.Error() != tc.fail {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			n := int64(-1)
			if data.Total != nil {
				n = *data.Total
			}
			if n != tc.wantTotal || data.Next != tc.next || len(data.Text) > sampleBytes || tc.meta && data.Text != "" {
				t.Fatal(n, data.Next, data.Read)
			}
			if tc.name == "head" && fmt.Sprint(methods) != "[HEAD]" {
				t.Fatal(methods)
			}
			if tc.name == "open ended chunked" && !data.Partial {
				t.Fatal("lost truncation")
			}
		})
	}
}
