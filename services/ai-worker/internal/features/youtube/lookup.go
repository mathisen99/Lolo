package youtube

import "strings"

func Lookup(kind, target, page string) (Request, error) {
	var r Request
	var err error
	resourceKind := kind
	switch kind {
	case "video":
		if page != "" {
			return Request{}, errArgs
		}
		ids := []string{target}
		if !strings.Contains(target, "://") && strings.Contains(target, ",") {
			ids = strings.Split(target, ",")
		}
		if len(ids) > 10 {
			return Request{}, errArgs
		}
		for i, id := range ids {
			ids[i], err = reference("video", id)
			if err != nil {
				return Request{}, err
			}
		}
		r, err = newRequest("videos", "snippet,contentDetails,statistics,liveStreamingDetails", "id,snippet(title,description,channelId,channelTitle,publishedAt,liveBroadcastContent),contentDetails(duration,caption),statistics(viewCount,likeCount,commentCount),liveStreamingDetails(scheduledStartTime,actualStartTime,actualEndTime,concurrentViewers)", page, "")
		r.params.Set("id", strings.Join(ids, ","))
		r.label = "video " + strings.Join(ids, ",")
		return r, err
	case "channel":
		r, err = newRequest("channels", "snippet,statistics,contentDetails", "id,snippet(title,description,customUrl,publishedAt),statistics(viewCount,subscriberCount,hiddenSubscriberCount,videoCount),contentDetails(relatedPlaylists(uploads))", page, "")
	case "playlist":
		r, err = newRequest("playlists", "snippet,contentDetails", "id,snippet(title,description,channelId,channelTitle,publishedAt),contentDetails(itemCount)", page, "")
	case "playlist_items":
		resourceKind = "playlist"
		r, err = newRequest("playlistItems", "snippet,contentDetails", "id,snippet(title,position,videoOwnerChannelTitle),contentDetails(videoId,videoPublishedAt)", page, "10")
	default:
		return Request{}, errArgs
	}
	if err != nil {
		return Request{}, err
	}
	ref, err := reference(resourceKind, target)
	if err != nil {
		return Request{}, err
	}
	filter := "id"
	if kind == "channel" && strings.HasPrefix(ref, "@") {
		filter = "forHandle"
	}
	if kind == "playlist_items" {
		filter = "playlistId"
	}
	r.params.Set(filter, ref)
	r.label = kind + " " + ref
	return r, nil
}
