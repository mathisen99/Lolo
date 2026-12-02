package youtube

import (
	"slices"
	"strings"
)

func Search(kind, query, channel, order, page string) (Request, error) {
	query = strings.TrimSpace(query)
	if !validText(query, 300) || (query == "" && channel == "") || (channel != "" && !channelPattern.MatchString(channel)) || !slices.Contains([]string{"date", "relevance", "viewCount"}, order) {
		return Request{}, errArgs
	}
	r, err := newRequest("search", "snippet", "id(videoId,channelId,playlistId),snippet(title,description,channelId,channelTitle,publishedAt,liveBroadcastContent)", page, "6")
	if err != nil {
		return Request{}, err
	}
	switch kind {
	case "video", "channel", "playlist":
		r.params.Set("type", kind)
	case "live", "upcoming":
		r.params.Set("type", "video")
		r.params.Set("eventType", kind)
	default:
		return Request{}, errArgs
	}
	if query != "" {
		r.params.Set("q", query)
	}
	if channel != "" {
		r.params.Set("channelId", channel)
	}
	r.params.Set("order", order)
	r.label = "search " + kind + " " + strings.TrimSpace(query+" "+channel)
	return r, nil
}
