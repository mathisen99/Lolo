package irc

import (
	"context"
	"crypto/rand"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/feedwatch"
	"lolo.local/irc-gateway/internal/state"
)

func (g *Gateway) runFeedWatches(ctx context.Context, worker feedwatch.Worker) {
	p := feedwatch.Poller{DB: g.DB, Worker: worker, Input: g.Config.FeedInput, Output: g.Config.FeedOutput}
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		if e := p.Poll(ctx, time.Now()); e != nil && ctx.Err() == nil {
			g.log("", "WARN", "feed.poll", "Could not complete the feed poll")
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func noticeLine(n state.FeedNotice, bodyLimit int) string {
	for _, raw := range []string{n.Room, n.Name, n.Item.Title, n.Item.URL} {
		if !utf8.ValidString(raw) || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
			return ""
		}
	}
	command := "PRIVMSG " + n.Room + " :"
	prefix := "[" + n.Name
	suffix := " " + n.Item.URL
	limit := 510 - len(command)
	account, social := v1.ParseSocialSource(n.Source)
	if n.Source == v1.HackerNewsTop {
		id, err := strconv.ParseInt(n.Item.ID, 10, 64)
		if err != nil || id < 1 || strconv.FormatInt(id, 10) != n.Item.ID || n.Item.Position < 1 || n.Checked <= 0 {
			return ""
		}
		limit = min(limit, bodyLimit)
		checked := time.UnixMilli(n.Checked).UTC()
		prefix = fmt.Sprintf("\x02HN #%d\x02 at %s · ", n.Item.Position, checked.Format("15:04 UTC"))
		thread := "https://news.ycombinator.com/item?id=" + n.Item.ID
		suffix = " | Comments " + thread
		article := " | Article " + n.Item.URL
		// The discussion links to the article too. Keep it and a readable
		// headline if the publisher URL would crowd out the headline.
		if n.Item.URL != "" && n.Item.URL != thread && len(prefix)+min(48, len(n.Item.Title))+len(article)+len(suffix) <= limit {
			suffix = article + suffix
		}
	} else if social {
		limit = min(limit, bodyLimit)
		prefix = "\x02" + n.Name + "\x02 · "
		suffix = " | " + n.Item.URL
		if len(prefix)+len(suffix)+min(len(n.Item.Title), 48) > limit && account.Platform == "bluesky" {
			prefix = "\x02Bluesky\x02 · "
		}
	} else {
		if n.Ranked {
			prefix += fmt.Sprintf(" #%d", n.Item.Position)
		}
		prefix += "] "
		if len(prefix)+len(suffix) > limit-10 {
			suffix = ""
		}
	}
	title := n.Item.Title
	if social && n.Item.Summary != "" {
		title += "…"
	}
	space := limit - len(prefix) - len(suffix)
	if space < 1 || title == "" {
		return ""
	}
	if len(title) > space {
		if space <= len("…") {
			return ""
		}
		end := space - len("…")
		for !utf8.RuneStart(title[end]) {
			end--
		}
		title = title[:end] + "…"
	}
	return command + prefix + title + suffix
}

func (s *session) deliverFeed(ctx context.Context) error {
	if !s.ready || s.upstream.state == "disconnected" {
		return nil
	}
	var rooms []string
	for room := range s.members {
		if !s.allowsChannel(room) {
			continue
		}
		rooms = append(rooms, room)
	}
	if len(rooms) == 0 {
		return nil
	}
	notices, e := s.g.DB.FeedNotices(rooms, time.Now())
	if e != nil {
		return e
	}
	if len(notices) == 0 {
		return nil
	}
	policy, e := s.g.DB.ToolPolicy()
	if e != nil {
		return e
	}
	for _, n := range notices {
		role, e := s.g.DB.ChannelRole(n.Owner, n.Room)
		if e != nil {
			return e
		}
		if !policy.Allows(role, toolspec.FeedWatches.Name, "create") {
			continue
		}
		line := noticeLine(n, s.channelLineLimit(s.fold(n.Room), n.Room))
		if line == "" {
			continue
		}
		// The writer runs separately from the IRC session. Capture the sender
		// and filter the actual formatted excerpt, never the full feed item.
		nick, nickKey := s.nick, s.fold(s.nick)
		body := s.g.Trace.ChatText(strings.TrimPrefix(line, "PRIVMSG "+n.Room+" :"))
		p := aiPacket{
			ctx: ctx, line: line,
			before: func() (bool, error) {
				role, err := s.g.DB.ChannelRole(n.Owner, n.Room)
				if err != nil {
					return false, err
				}
				current, err := s.g.DB.ToolPolicy()
				if err != nil || !current.Allows(role, toolspec.FeedWatches.Name, "create") {
					return false, err
				}
				return s.g.DB.ClaimFeed(n, time.Now())
			},
			unsent: func() error { return s.g.DB.ReleaseFeed(n) },
			written: func() error {
				now := time.Now()
				if e := s.g.DB.FeedWritten(n, now); e != nil {
					return e
				}
				if body != "" {
					s.remember(n.Room, nickKey, "", now, v1.Line{
						Speaker: nick, Person: "bot", MessageID: rand.Text(),
						Time: now.UTC().Format(time.RFC3339Nano), Text: body,
					})
				}
				summary := fmt.Sprintf("Wrote news alert for watch %d", n.Watch)
				if n.Source == v1.HackerNewsTop {
					summary += fmt.Sprintf(" (HN item %s, #%d at %s)", n.Item.ID, n.Item.Position, time.UnixMilli(n.Checked).UTC().Format(time.RFC3339))
				}
				s.logChannel(n.Room, "INFO", "feed.sent", summary)
				return nil
			},
		}
		select {
		case s.w.aiOut <- p:
		default:
		}
		return nil
	}
	return nil
}
