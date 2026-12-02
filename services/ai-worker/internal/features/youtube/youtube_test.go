package youtube

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestReferencesAndRequests(t *testing.T) {
	const vid = "jNQXAC9IVRw"
	for _, target := range []string{vid, "https://www.youtube.com/watch?v=" + vid + "&t=1", "https://youtu.be/" + vid + "?si=tag", "https://m.youtube.com/shorts/" + vid, "youtube.com/live/" + vid} {
		r, err := Lookup("video", target, "")
		if err != nil || r.params.Get("id") != vid {
			t.Fatal(target, r, err)
		}
	}
	channel, err := Lookup("channel", "https://youtube.com/@YouTube/videos", "")
	if err != nil || channel.params.Get("forHandle") != "@YouTube" {
		t.Fatal(channel, err)
	}
	entries, err := Lookup("playlist_items", "https://youtube.com/watch?v="+vid+"&list=PL_example", "abc==")
	if err != nil || entries.params.Get("playlistId") != "PL_example" || entries.params.Get("pageToken") != "abc==" {
		t.Fatal(entries, err)
	}
	videos, err := Lookup("video", vid+","+vid, "")
	if err != nil || videos.params.Get("id") != vid+","+vid {
		t.Fatal(videos, err)
	}
	comment, err := Comments("comment", "https://youtube.com/watch?v="+vid+"&lc=top.reply", "", "")
	if err != nil || comment.params.Get("id") != "top.reply" || comment.params.Has("maxResults") {
		t.Fatal(comment, err)
	}
	replies, err := Comments("replies", "top", "", "next")
	if err != nil || replies.params.Get("parentId") != "top" || replies.params.Get("pageToken") != "next" {
		t.Fatal(replies, err)
	}
	for _, target := range []string{"https://example.org/watch?v=" + vid, "https://youtube.com.example.org/watch?v=" + vid, "", "https://user@youtube.com/watch?v=" + vid} {
		if _, err := Lookup("video", target, ""); err == nil {
			t.Error("invalid URL accepted", target)
		}
	}
	if _, e := Lookup("video", vid, "next"); e == nil {
		t.Fatal("video lookup accepted page token")
	}
	if _, e := Search("live", "", "", "relevance", ""); e == nil {
		t.Fatal("unfiltered broad search")
	}
}

func TestCommentsAndProviderErrors(t *testing.T) {
	var count int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count++
		if r.Header.Get("X-Goog-Api-Key") != "fixture" || r.URL.Query().Has("key") || r.Method != "GET" {
			t.Error("incorrect credential transport")
		}
		if r.URL.Path != "/commentThreads" || r.URL.Query().Get("textFormat") != "plainText" || r.URL.Query().Get("order") != "time" || r.URL.Query().Get("searchTerms") != "sound" {
			t.Error("incorrect comment request", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		if count == 2 {
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"error":{"errors":[{"reason":"commentsDisabled"}]}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"nextPageToken": "page2", "items": []any{map[string]any{"snippet": map[string]any{"totalReplyCount": 2, "topLevelComment": map[string]any{"id": "parent", "snippet": map[string]any{"videoId": "jNQXAC9IVRw", "textDisplay": strings.Repeat("音", 700)}}}}}})
	}))
	defer srv.Close()
	c := New("fixture")
	c.endpoint = srv.URL + "/"
	r, err := Comments("newest", "jNQXAC9IVRw", "sound", "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.Read(t.Context(), r)
	if err != nil || len(p.Items) != 1 || p.Next != "page2" {
		t.Fatal(p, err)
	}
	text := field(object(object(object(p.Items[0], "snippet"), "topLevelComment"), "snippet"), "textDisplay")
	if len([]rune(text)) != 501 || !strings.HasSuffix(field(p.Items[0], "url"), "&lc=parent") {
		t.Fatal("comment projection")
	}
	if _, err = c.Read(t.Context(), r); err == nil || err.Error() != "youtube_comments_disabled" {
		t.Fatal(err)
	}
}

func TestSearchCacheAndRedirectBoundary(t *testing.T) {
	var requests, followed atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Add(1) }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Query().Get("pageToken") != "" {
			http.Redirect(w, r, other.URL, 302)
			return
		}
		if r.URL.Query().Get("eventType") != "live" || r.URL.Query().Get("type") != "video" {
			t.Error("incorrect live search")
		}
		_, _ = w.Write([]byte(`{"items":[{"id":{"videoId":"jNQXAC9IVRw"},"snippet":{"title":"One &amp; two"}}]}`))
	}))
	defer srv.Close()
	c := New("fixture")
	c.endpoint = srv.URL + "/"
	r, _ := Search("live", "news", "", "date", "")
	for range 2 {
		p, err := c.Read(t.Context(), r)
		if err != nil || field(object(p.Items[0], "snippet"), "title") != "One & two" {
			t.Fatal(p, err)
		}
	}
	next, _ := Search("live", "news", "", "date", "next")
	if _, err := c.Read(t.Context(), next); err == nil || requests.Load() != 2 || followed.Load() != 0 {
		t.Fatal("cache or redirect boundary", err, requests.Load(), followed.Load())
	}
}
