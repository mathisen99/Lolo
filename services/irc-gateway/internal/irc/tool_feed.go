package irc

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/addressing"
	"lolo.local/irc-gateway/internal/feedwatch"
	"lolo.local/irc-gateway/internal/state"
)

type feedCompletion struct {
	checked  time.Time
	job      toolJob
	watch    state.FeedWatch
	snapshot v1.FeedSnapshot
	current  bool
	op       string
}

func (s *session) feedTool(j toolJob, a map[string]string) {
	bad := v1.ToolResult{Status: "invalid_arguments"}
	op := a["action"]
	w := state.FeedWatch{}
	roomOnly := false
	if op != "" {
		role, err := s.g.DB.Role(j.q.mask)
		if err != nil {
			s.toolDone(j, actionError(err))
			return
		}
		roomOnly = role != "admin" && role != "owner"
		if !roomOnly {
			j.q.usedNetworkAdmin = true
		}
	}
	if a["id"] != "" {
		id, e := strconv.ParseInt(a["id"], 10, 64)
		if e != nil || id < 1 || op == "create" || op == "list" {
			s.toolDone(j, bad)
			return
		}
		ws, e := s.g.DB.FeedWatches(j.ctx, "", id)
		if e != nil || len(ws) == 0 || roomOnly && ws[0].Room != j.q.key {
			s.toolDone(j, v1.ToolResult{Status: "watch_unavailable"})
			return
		}
		w = ws[0]
	}
	if op != "" && op != "create" && op != "list" && w.ID == 0 {
		s.toolDone(j, bad)
		return
	}
	switch op {
	case "list", "inspect", "pause", "resume", "remove":
		for k, v := range a {
			if k != "action" && k != "id" && v != "" {
				s.toolDone(j, bad)
				return
			}
		}
		switch op {
		case "list":
			ws, e := s.g.DB.FeedWatches(j.ctx, "", 0)
			if e != nil {
				s.toolDone(j, actionError(e))
				return
			}
			if roomOnly {
				ws = slices.DeleteFunc(ws, func(w state.FeedWatch) bool { return w.Room != j.q.key })
			}
			s.toolDone(j, v1.ToolResult{Status: "ok", Count: len(ws), Data: ws})
		case "inspect":
			s.toolDone(j, v1.ToolResult{Status: "ok", Count: 1, Data: w})
		default:
			e := s.g.DB.SetFeedState(w.ID, op)
			if e != nil {
				s.toolDone(j, v1.ToolResult{Status: "watch_unavailable"})
				return
			}
			s.toolDone(j, v1.ToolResult{Status: "ok", Count: 1, Data: map[string]any{"id": w.ID, "operation": op}})
		}
		return
	}
	source := strings.TrimSpace(a["source"])
	account, social := v1.ParseSocialSource(source)
	if social {
		if op == "" || a["order"] != "feed" {
			s.toolDone(j, bad)
			return
		}
		source = account.Source()
	} else if source != v1.HackerNewsTop {
		u, e := url.Parse(source)
		if e != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
			s.toolDone(j, bad)
			return
		}
		u.Host = strings.ToLower(u.Host)
		u.Fragment = ""
		source = u.String()
	}
	cutoff := 10
	if social {
		cutoff = v1.FeedLimit
	}
	if value := a["limit"]; value != "" {
		n, e := strconv.Atoi(value)
		if e != nil || n < 1 || n > v1.FeedLimit {
			s.toolDone(j, bad)
			return
		}
		cutoff = n
	}
	if op != "" {
		if op != "edit" && op != "create" {
			s.toolDone(j, bad)
			return
		}
		w.Room = s.fold(a["channel"])
		if w.Room == "" {
			w.Room = j.q.key
		}
		if roomOnly && w.Room != j.q.key {
			s.toolDone(j, v1.ToolResult{Status: "not_permitted"})
			return
		}
		if !addressing.Channel(w.Room) || !s.allowsChannel(w.Room) || s.members[w.Room] == nil {
			s.toolDone(j, v1.ToolResult{Status: "channel_unavailable"})
			return
		}
		if a["order"] != "ranked" && a["order"] != "feed" || a["initial"] != "" && a["initial"] != "current" {
			s.toolDone(j, bad)
			return
		}
		w.Ranked = source == v1.HackerNewsTop || a["order"] == "ranked"
		w.Topic = strings.TrimSpace(a["topic"])
		w.Terms, w.Hints = feedwatch.NormalizeTerms(a["terms"]), feedwatch.NormalizeTerms(a["hints"])
		if w.Topic == "" && (w.Terms != "" || w.Hints != "") || strings.IndexFunc(w.Topic, unicode.IsControl) >= 0 {
			s.toolDone(j, bad)
			return
		}
		w.Owner = j.q.mask
	}
	w.Source, w.Cutoff = source, cutoff
	worker, ok := s.g.Worker.(feedwatch.Worker)
	if !ok {
		s.toolDone(j, v1.ToolResult{Status: "feed_unavailable"})
		return
	}
	current := a["initial"] == "current"
	req := v1.FeedFetch{Source: source, Limit: cutoff}
	if op != "" && w.Ranked && source != v1.HackerNewsTop {
		req.VerifyRankFor = j.q.request.ID
		req.Metered = j.q.request.Metered
	}
	qctx, sessionCtx := j.q.ctx, s.ai.ctx
	go func() {
		ctx, cancel := context.WithTimeout(qctx, 45*time.Second)
		defer cancel()
		stop := context.AfterFunc(j.ctx, cancel)
		defer stop()
		checked := time.Now()
		snap, e := worker.FetchFeed(ctx, req)
		if e != nil {
			snap.Failure = "feed_unavailable"
		}
		select {
		case s.feedFinished <- feedCompletion{checked: checked, job: j, watch: w, snapshot: snap, current: current, op: op}:
		case <-sessionCtx.Done():
		}
	}()
}

func (s *session) finishFeed(f feedCompletion) {
	j := f.job
	if j.ctx.Err() != nil || j.q.ctx.Err() != nil || !s.current(j.q) || !s.grants(j.q).Has(j.call.Name, f.op) {
		s.toolDone(j, v1.ToolResult{Status: "not_permitted"})
		return
	}
	if f.snapshot.Failure != "" {
		status := v1.FeedFailure(f.snapshot.Failure)
		s.toolDone(j, v1.ToolResult{Status: status})
		return
	}
	if f.op == "" {
		if err := s.g.DB.QueueReadNews(j.ctx, j.q.key, f.watch.Source, f.watch.Cutoff, f.snapshot.Items, time.Now()); err != nil {
			s.g.log(s.id, "WARN", "news.archive", "Could not archive feed read")
		}
		var links []string
		for _, item := range f.snapshot.Items {
			u, err := url.Parse(item.URL)
			if err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil && len(item.URL) <= 2048 && !slices.Contains(links, item.URL) {
				links = append(links, item.URL)
			}
		}
		s.toolDone(j, v1.ToolResult{Status: "ok", Count: len(f.snapshot.Items), ResourceURLs: links, Data: map[string]any{"name": f.snapshot.Name, "publisher_description": f.snapshot.Description, "source": f.watch.Source, "items": f.snapshot.Items}})
		return
	}
	w := f.watch
	if requested, social := v1.ParseSocialSource(w.Source); social {
		account, ok := v1.ParseSocialSource(f.snapshot.AccountSource)
		if !ok || !account.Pinned || account.Platform != requested.Platform || requested.Pinned && requested != account {
			s.toolDone(j, v1.ToolResult{Status: "social_account_unavailable"})
			return
		}
		w.Source = account.Source()
		w.SourceName = f.snapshot.Name
	}
	if w.Ranked && w.Source != v1.HackerNewsTop && !f.snapshot.Ranked {
		s.toolDone(j, v1.ToolResult{Status: "ranking_unverified", Data: "The publisher metadata does not establish a ranked list. Report the supplied ordering and obtain a ranked source or ask whether publisher order is wanted."})
		return
	}
	if !s.allowsChannel(w.Room) || s.members[w.Room] == nil {
		s.toolDone(j, v1.ToolResult{Status: "channel_unavailable"})
		return
	}
	id, e := s.g.DB.SaveFeedWatch(j.ctx, w, f.snapshot, f.current, f.checked)
	if errors.Is(e, sql.ErrNoRows) {
		s.toolDone(j, v1.ToolResult{Status: "watch_unavailable"})
		return
	}
	if e != nil {
		s.toolDone(j, actionError(e))
		return
	}
	w.ID = id
	s.toolDone(j, v1.ToolResult{Status: "ok", Count: 1, Data: w})
}
