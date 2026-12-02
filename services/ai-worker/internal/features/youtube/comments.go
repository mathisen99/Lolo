package youtube

func Comments(mode, target, terms, page string) (Request, error) {
	const commentFields = "id,snippet(authorDisplayName,textDisplay,publishedAt,likeCount,videoId)"
	var r Request
	switch mode {
	case "comment", "replies":
		if terms != "" {
			return Request{}, errArgs
		}
		id, err := reference("comment", target)
		if err != nil {
			return Request{}, err
		}
		filter, size := "parentId", "8"
		if mode == "comment" {
			filter, size = "id", ""
		}
		r, err = newRequest("comments", "snippet", commentFields, page, size)
		if err != nil {
			return Request{}, err
		}
		r.params.Set(filter, id)
		r.label = mode + " " + id
	case "newest", "relevant":
		id, err := reference("video", target)
		if err != nil || !validText(terms, 200) {
			return Request{}, errArgs
		}
		r, err = newRequest("commentThreads", "snippet", "snippet(totalReplyCount,topLevelComment("+commentFields+"))", page, "8")
		if err != nil {
			return Request{}, err
		}
		r.params.Set("videoId", id)
		order := "relevance"
		if mode == "newest" {
			order = "time"
		}
		r.params.Set("order", order)
		if terms != "" {
			r.params.Set("searchTerms", terms)
		}
		r.label = mode + " comments " + id
	default:
		return Request{}, errArgs
	}
	r.params.Set("textFormat", "plainText")
	return r, nil
}
