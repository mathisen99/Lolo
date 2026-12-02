package workerclient

import (
	"context"
	"time"

	v1 "lolo.local/contracts/v1"
)

func (c *Client) FetchFeed(ctx context.Context, q v1.FeedFetch) (r v1.FeedSnapshot, err error) {
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	path := v1.FeedFetchPath
	if _, social := v1.ParseSocialSource(q.Source); social {
		path = v1.FreeSocialFetchPath
	}
	err = c.PostLimit(ctx, path, q, &r, v1.FeedPayloadLimit)
	return
}
func (c *Client) ClassifyFeed(ctx context.Context, b v1.FeedBatch) (r v1.FeedVerdict, err error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err = c.Post(ctx, v1.FeedClassifyPath, b, &r)
	return
}

func (c *Client) EmbedNews(ctx context.Context, q v1.NewsEmbedRequest) (r v1.NewsEmbeddings, e error) {
	e = c.PostLimit(ctx, v1.NewsEmbedPath, q, &r, 64<<10)
	return
}
