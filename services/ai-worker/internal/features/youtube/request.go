// Package youtube reads public metadata with the YouTube Data API v3.
package youtube

import (
	"errors"
	"net/url"
	"strings"
	"unicode"
)

var errArgs = errors.New("invalid_youtube_arguments")

// Request has a fixed Google resource and field projection; caller input only supplies filters.
type Request struct {
	resource string
	params   url.Values
	label    string
}

func (r Request) Label() string { return r.label }

func newRequest(resource, parts, fields, page string, pageSize string) (Request, error) {
	q := url.Values{"part": {parts}, "fields": {"items(" + fields + ")"}}
	if pageSize != "" {
		q.Set("maxResults", pageSize)
		q.Set("fields", "nextPageToken,"+q.Get("fields"))
	}
	if page != "" {
		if pageSize == "" || !validText(page, 1024) {
			return Request{}, errArgs
		}
		q.Set("pageToken", page)
	}
	return Request{resource: resource, params: q, label: resource}, nil
}

func validText(s string, limit int) bool {
	return len(s) <= limit && strings.IndexFunc(s, unicode.IsControl) < 0
}
