package irc

import (
	"context"
	"slices"
	"testing"
	"time"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func TestToolPolicyRevocationAndSinglePublication(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{}, "test")
	s.ai = newAI(context.Background())
	q := &question{mask: "reader!id@host", key: "#test-room", nick: "Reader", started: time.Now(), ctx: context.Background(), request: v1.Request{ID: "req", Tools: true}}
	if _, err := g.DB.Exec("INSERT INTO users VALUES(?,?,'owner')", g.DB.Network, "boss!id@host"); err != nil {
		t.Fatal(err)
	}
	boss := state.Actor{Mask: "boss!id@host"}
	s.members[q.key] = map[string]string{"reader": q.mask}
	q.room = &channelInfo{}
	s.info[q.key] = q.room
	s.ai.active[q.request.ID] = q
	s.advertiseTools(q)
	c := v1.ToolCall{RequestID: "req", CallID: "a", Round: 1, Name: "read_page", Operation: "basic", Phase: "authorize"}
	if s.externalCall(q, c).Status != "ok" {
		t.Fatal("normal read denied")
	}
	if err := g.DB.SetToolRule(boss, "read_page.rendered", "admin"); err != nil {
		t.Fatal(err)
	}
	c.Operation = "rendered"
	if s.externalCall(q, c).Status != "not_permitted" {
		t.Fatal("stale permission allowed render")
	}
	if err := g.DB.SetToolRule(state.Actor{Mask: "boss!id@other"}, "read_page", "off"); err != state.ErrDenied {
		t.Fatal("nick-only policy change")
	}
	c.CallID = "b"
	c.Name = "create_paste"
	c.Operation = "requested"
	if s.externalCall(q, c).Status != "ok" {
		t.Fatal("paste denied")
	}
	c.Phase = "finish"
	c.Status = "ok"
	c.Detail = "https://botbin.net/fixture"
	s.externalCall(q, c)
	c.CallID = "c"
	c.Phase = "authorize"
	if s.externalCall(q, c).Status != "already_attempted" || q.pasteURL != "https://botbin.net/fixture" {
		t.Fatal("duplicate upload allowed")
	}
	if err := g.DB.SetToolRule(boss, "read_page.basic", "off"); err != nil || s.current(q) {
		t.Fatal("revoked answer still deliverable", err)
	}
}

func TestPagePublisherUsesVerifiedMaskForTier(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{}, "test")
	s.ai = newAI(context.Background())
	for _, tc := range []struct{ mask, role, tier string }{
		{"reader!id@host", "normal", ""}, {"mod!id@trusted", "admin", "extended"}, {"boss!id@trusted", "owner", "extended"}, {"boss!id@other", "normal", ""}, {"ignored!id@host", "ignored", ""},
	} {
		if _, err := g.DB.Exec("INSERT INTO users VALUES(?,?,?)", g.DB.Network, tc.mask, tc.role); err != nil {
			t.Fatal(err)
		}
		q := &question{mask: tc.mask, key: "#test-room", started: time.Now(), ctx: context.Background(), request: v1.Request{ID: "req", Tools: true}}
		s.advertiseTools(q)
		c := v1.ToolCall{RequestID: "req", CallID: "site", Name: "publish_page", Phase: "authorize", Round: 1}
		c.Operation = "extended"
		if res := s.externalCall(q, c); res.Status != "not_permitted" {
			t.Fatal("forged tier", res)
		}
		c.Operation = ""
		res := s.externalCall(q, c)
		if tc.tier == "" {
			if res.Status != "not_permitted" {
				t.Fatal("ignored user allowed")
			}
			continue
		}
		if res.Status != "ok" || res.Data != tc.tier {
			t.Fatal(tc.mask, res)
		}
		c.Phase = "finish"
		c.Status = "page_dependency_budget_exceeded"
		s.externalCall(q, c)
		c.CallID = "revised"
		c.Phase = "authorize"
		if res := s.externalCall(q, c); res.Status != "ok" {
			t.Fatal("corrected page denied", res)
		}
		c.Phase = "finish"
		c.Status = "ok"
		c.Detail = "https://botbin.net/site/aB0012cD3456"
		s.externalCall(q, c)
		if q.pasteURL != c.Detail {
			t.Fatal("missing page receipt", q.pasteURL)
		}
		c.Name = "create_paste"
		c.Phase = "authorize"
		c.CallID = "second"
		c.Operation = "requested"
		if duplicate := s.externalCall(q, c); duplicate.Status != "already_attempted" {
			t.Fatal("duplicate publication", duplicate)
		}
	}
}

func TestSongRecordsHostedAndFallbackLinks(t *testing.T) {
	g := fixture(t)
	s := newSession(g, &wire{}, "test")
	s.ai = newAI(context.Background())
	q := &question{mask: "reader!id@host", key: "#test-room", nick: "Reader", started: time.Now(), ctx: context.Background(), request: v1.Request{ID: "req", Tools: true}}
	s.members[q.key] = map[string]string{"reader": q.mask}
	q.room = &channelInfo{}
	s.info[q.key] = q.room
	s.ai.active[q.request.ID] = q
	s.advertiseTools(q)

	call := v1.ToolCall{RequestID: "req", CallID: "song", Name: toolspec.Song.Name, Phase: "authorize", Round: 1}
	if result := s.externalCall(q, call); result.Status != "ok" {
		t.Fatal(result)
	}
	hosted := "https://botbin.net/fixture"
	fallback := "https://suno.com/song/67ea102d-52e0-41f1-96bf-746a9d15f498"
	call.Phase, call.Status = "finish", "ok"
	call.Detail = hosted + " " + fallback + " https://example.com/fixture | failures: https://botbin.net/unconfirmed"
	if result := s.externalCall(q, call); result.Status != "ok" {
		t.Fatal(result)
	}
	if !slices.Equal(q.artifactURLs, []string{hosted, fallback}) {
		t.Fatal(q.artifactURLs)
	}
	for _, link := range q.artifactURLs {
		var count int
		err := g.DB.QueryRow("SELECT count(*) FROM artifact_receipts WHERE network=? AND build=? AND kind=? AND url=?", g.DB.Network, q.request.ID, call.Name, link).Scan(&count)
		if err != nil || count != 1 {
			t.Fatal(link, count, err)
		}
	}
}
