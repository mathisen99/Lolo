package socialfeed

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	v1 "lolo.local/contracts/v1"
)

const appView = "https://public.api.bsky.app/xrpc/"

var recordKey = regexp.MustCompile("^[a-zA-Z0-9._~:-]{1,512}$")

func (p provider) bluesky(ctx context.Context, a v1.SocialAccount, limit int) (v1.FeedSnapshot, error) {
	var snap v1.FeedSnapshot
	var profile struct{ DID, Handle string }
	if err := p.get(ctx, appView+"app.bsky.actor.getProfile", url.Values{"actor": {a.Account}}, &profile); err != nil {
		return snap, err
	}
	identity, ok := v1.ParseSocialSource("bluesky:" + profile.DID)
	handle, valid := v1.ParseSocialSource("bluesky:" + profile.Handle)
	if !ok || !identity.Pinned || !valid || handle.Pinned || a != identity && a != handle {
		return snap, failure{code: "social_account_unavailable"}
	}
	snap.AccountSource = identity.Source()
	snap.Name = "Bluesky @" + handle.Account
	values := url.Values{"actor": {identity.Account}, "filter": {"posts_with_replies"}, "limit": {strconv.Itoa(max(10, limit))}, "includePins": {"false"}}
	seen := map[string]bool{}
	for range 3 {
		var page struct {
			Cursor string
			Feed   *[]struct {
				Reason *struct {
					Type string `json:"$type"`
				}
				Post struct {
					URI     string
					Indexed time.Time `json:"indexedAt"`
					Author  struct{ DID string }
					Record  struct {
						Type string `json:"$type"`
						Text string
					}
				}
			}
		}
		if err := p.get(ctx, appView+"app.bsky.feed.getAuthorFeed", values, &page); err != nil {
			return snap, err
		}
		if page.Feed == nil {
			return snap, failure{code: "invalid_feed"}
		}
		for _, entry := range *page.Feed {
			r := entry.Post
			if entry.Reason != nil || r.Author.DID != identity.Account || r.Record.Type != "app.bsky.feed.post" {
				continue
			}
			key, ok := strings.CutPrefix(r.URI, "at://"+identity.Account+"/app.bsky.feed.post/")
			if !ok || !recordKey.MatchString(key) || key == "." || key == ".." || r.Indexed.IsZero() {
				return snap, failure{code: "invalid_feed"}
			}
			if seen[key] {
				continue
			}
			item := post(key, "https://bsky.app/profile/"+identity.Account+"/post/"+key, r.Record.Text, r.Indexed, len(snap.Items)+1)
			if item.Title == "" {
				continue
			}
			seen[key] = true
			snap.Items = append(snap.Items, item)
			if len(snap.Items) == limit {
				return snap, nil
			}
		}
		if page.Cursor == "" || page.Cursor == values.Get("cursor") {
			break
		}
		values.Set("cursor", page.Cursor)
	}
	return snap, nil
}
