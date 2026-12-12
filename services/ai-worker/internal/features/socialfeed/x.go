package socialfeed

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	v1 "lolo.local/contracts/v1"
)

// FxTwitter's public v2 endpoints accept handles and stable id:<number> selectors.
const fxProfiles = "https://api.fxtwitter.com/2/profile/"

type xUser struct {
	ID         string
	ScreenName string `json:"screen_name"`
	Protected  *bool
}

type xStatus struct {
	Type, ID, Text string
	Author         xUser
	Created        int64     `json:"created_timestamp"`
	RepostedBy     *struct{} `json:"reposted_by"`
}

func xNumber(s string) bool { a, ok := v1.ParseSocialSource("x:id:" + s); return ok && a.Pinned }

func (p provider) x(ctx context.Context, requested v1.SocialAccount, limit int) (v1.FeedSnapshot, error) {
	var snap v1.FeedSnapshot
	var profile struct {
		Code int
		User xUser
	}
	// A saved ID can still be verified on the public timeline when the
	// separate profile lookup is down. Never bypass a denial or a retry delay.
	err := p.get(ctx, fxProfiles+requested.Account, nil, &profile)
	code := profile.Code
	if err != nil {
		f, ok := err.(failure)
		if !ok || f.retry > 0 {
			return snap, err
		}
		code = f.httpStatus
	}
	if requested.Pinned && profile.User == (xUser{}) && (code == 404 || code >= 500 && code < 600) {
		return p.xTimeline(ctx, requested, "", limit)
	}
	if err != nil {
		return snap, err
	}
	u := profile.User
	handle, valid := v1.ParseSocialSource("x:" + u.ScreenName)
	if profile.Code != 200 || !valid || handle.Pinned || !xNumber(u.ID) || u.Protected == nil || *u.Protected {
		return snap, failure{code: "social_account_unavailable"}
	}
	pinned := v1.SocialAccount{Platform: "x", Account: "id:" + u.ID, Pinned: true}
	if requested != handle && requested != pinned {
		return snap, failure{code: "social_account_unavailable"}
	}
	return p.xTimeline(ctx, pinned, handle.Account, limit)
}

func (p provider) xTimeline(ctx context.Context, pinned v1.SocialAccount, handle string, limit int) (v1.FeedSnapshot, error) {
	var snap v1.FeedSnapshot
	authorID := strings.TrimPrefix(pinned.Account, "id:")
	verifyAuthor := handle == ""
	params := url.Values{"count": {strconv.Itoa(min(limit, 20))}, "with_replies": {"1"}}
	seen := map[string]bool{}
	cursors := map[string]bool{}
	for range 3 {
		var page struct {
			Code    int
			Results []xStatus
			Cursor  struct{ Bottom string }
		}
		if err := p.get(ctx, fxProfiles+pinned.Account+"/statuses", params, &page); err != nil {
			return snap, err
		}
		if page.Code != 200 || page.Results == nil {
			return snap, failure{code: "invalid_feed"}
		}
		for _, s := range page.Results {
			if s.Type != "status" || s.RepostedBy != nil || s.Author.ID != authorID || seen[s.ID] {
				continue
			}
			if !xNumber(s.ID) || s.Created <= 0 || s.Author.Protected == nil || *s.Author.Protected {
				return snap, failure{code: "invalid_feed"}
			}
			if verifyAuthor {
				a, ok := v1.ParseSocialSource("x:" + s.Author.ScreenName)
				if !ok || a.Pinned || handle != "" && a.Account != handle {
					return snap, failure{code: "invalid_feed"}
				}
				handle = a.Account
			}
			item := post(s.ID, "https://x.com/"+handle+"/status/"+s.ID, s.Text, time.Unix(s.Created, 0), 0)
			if item.Title != "" {
				seen[s.ID] = true
				snap.Items = append(snap.Items, item)
			}
		}
		cursor := page.Cursor.Bottom
		if len(snap.Items) >= limit || len(page.Results) == 0 || cursor == "" || len(cursor) > 4096 || cursors[cursor] {
			break
		}
		cursors[cursor] = true
		params.Set("cursor", cursor)
	}
	if handle == "" {
		return snap, failure{code: "social_account_unavailable"}
	}
	snap.Name = "X @" + handle
	snap.AccountSource = pinned.Source()
	// A page may contain a pinned post or return more rows than requested.
	slices.SortStableFunc(snap.Items, func(a, b v1.FeedItem) int {
		if a.Published > b.Published {
			return -1
		}
		if a.Published < b.Published {
			return 1
		}
		if len(a.ID) != len(b.ID) {
			return len(b.ID) - len(a.ID)
		}
		return strings.Compare(b.ID, a.ID)
	})
	snap.Items = snap.Items[:min(len(snap.Items), limit)]
	for i := range snap.Items {
		snap.Items[i].Position = i + 1
	}
	return snap, nil
}
