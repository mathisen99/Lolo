package youtube

import (
	"html"
	"net/url"
	"time"
	"unicode/utf8"
)

type Page struct {
	Items     []map[string]any `json:"items"`
	Next      string           `json:"nextPageToken,omitempty"`
	FetchedAt time.Time        `json:"fetchedAt"`
}

func object(m map[string]any, key string) map[string]any {
	obj, _ := m[key].(map[string]any)
	return obj
}
func field(m map[string]any, key string) string { v, _ := m[key].(string); return v }

func shorten(m map[string]any, key string, n int) {
	s := field(m, key)
	if utf8.RuneCountInString(s) > n {
		m[key] = string([]rune(s)[:n]) + "…"
	}
}

func videoLink(id string) string { return "https://www.youtube.com/watch?v=" + url.QueryEscape(id) }

// The API's fields selector limits the shape. Trim external text before sending
// evidence to the model, preserving newlines and chapter timestamps.
func project(r Request, p Page) {
	for _, item := range p.Items {
		snippet := object(item, "snippet")
		id := field(item, "id")
		size := 2000
		if len(p.Items) > 1 {
			size = 360
		}
		switch r.resource {
		case "videos":
			item["url"] = videoLink(id)
		case "channels":
			item["url"] = "https://www.youtube.com/channel/" + url.PathEscape(id)
		case "playlists":
			item["url"] = "https://www.youtube.com/playlist?list=" + url.QueryEscape(id)
		case "playlistItems":
			if video := field(object(item, "contentDetails"), "videoId"); video != "" {
				item["url"] = videoLink(video)
			}
		case "search":
			ids := object(item, "id")
			switch {
			case field(ids, "videoId") != "":
				item["url"] = videoLink(field(ids, "videoId"))
			case field(ids, "channelId") != "":
				item["url"] = "https://www.youtube.com/channel/" + url.PathEscape(field(ids, "channelId"))
			case field(ids, "playlistId") != "":
				item["url"] = "https://www.youtube.com/playlist?list=" + url.QueryEscape(field(ids, "playlistId"))
			}
			if snippet != nil {
				snippet["title"] = html.UnescapeString(field(snippet, "title"))
				snippet["description"] = html.UnescapeString(field(snippet, "description"))
			}
		case "comments", "commentThreads":
			comment := item
			if r.resource == "commentThreads" {
				comment = object(snippet, "topLevelComment")
			}
			cs := object(comment, "snippet")
			shorten(cs, "textDisplay", 500)
			if video, cid := field(cs, "videoId"), field(comment, "id"); video != "" && cid != "" {
				item["url"] = videoLink(video) + "&lc=" + url.QueryEscape(cid)
			}
		}
		shorten(snippet, "description", size)
	}
}
