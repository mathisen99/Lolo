package publicweb

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestFeedHTTPValidatorsBackoffAndLimits(t *testing.T) {
	for _, tc := range []struct {
		code      int
		validator string
		ok        bool
	}{{304, "tag", true}, {304, "", false}, {429, "tag", false}, {200, "", false}} {
		client := &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
			if req.Header.Get("If-None-Match") != tc.validator {
				t.Fatal(req.Header)
			}
			return &http.Response{StatusCode: tc.code, Request: req, Header: http.Header{"Retry-After": {"1200"}, "Etag": {"next"}}, Body: io.NopCloser(strings.NewReader("too long")), ContentLength: -1}, nil
		})}
		f, e := conditionalGet(t.Context(), "https://example.org/feed", tc.validator, "", 4, client)
		if (e == nil) != tc.ok || f.Unchanged != tc.ok || f.RetryAfter != 1200 || f.ETag != "next" {
			t.Fatal(tc, f, e)
		}
	}
}
