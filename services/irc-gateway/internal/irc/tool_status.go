package irc

import (
	"strings"
	"time"

	"golang.org/x/sys/unix"
	v1 "lolo.local/contracts/v1"
)

func (s *session) requestStatus(j toolJob, now time.Time) v1.ToolResult {
	q := j.q
	result := s.botStatus(now)
	recent := []map[string]any{}
	rows, e := s.g.DB.Query(`SELECT b.id,b.at,EXISTS(SELECT 1 FROM events WHERE request_id=b.id AND name='ai.reply'),EXISTS(SELECT 1 FROM events WHERE request_id=b.id AND name='ai.echo'),coalesce((SELECT url FROM page_receipts WHERE build=b.id LIMIT 1),(SELECT url FROM revision_receipts WHERE build=b.id),''),coalesce((SELECT group_concat(url,' ') FROM artifact_receipts WHERE build=b.id AND network=b.network),'') FROM billing_requests b WHERE b.network=? AND b.person=? AND b.channel=? AND b.id!=? ORDER BY b.at DESC LIMIT 5`, s.g.DB.Network, s.g.DB.MemoryPerson("billing", j.subject().mask), q.request.Channel, q.request.ID)
	if e != nil {
		return actionError(e)
	}
	defer rows.Close()
	for rows.Next() {
		var id, url, artifacts string
		var at int64
		var sent, echo bool
		if e = rows.Scan(&id, &at, &sent, &echo, &url, &artifacts); e != nil {
			return actionError(e)
		}
		if v1.PageURL(url) {
			q.knownLinks = append(q.knownLinks, url)
		}
		links := strings.Fields(artifacts)
		q.knownLinks = append(q.knownLinks, links...)
		recent = append(recent, map[string]any{"request": id, "asked_at": time.UnixMilli(at).UTC().Format(time.RFC3339), "socket_write_observed": sent, "irc_peer_echo_observed": echo, "page_url": url, "published_links": links})
	}
	if e = rows.Err(); e != nil {
		return actionError(e)
	}
	result.Data.(map[string]any)["own_recent_requests_in_room"] = recent
	return result
}
func (s *session) botStatus(now time.Time) v1.ToolResult {
	data := map[string]any{"as_of": now.UTC().Format(time.RFC3339), "reconnects_this_run": max(0, s.g.registrations-1)}
	if !s.g.started.IsZero() {
		data["gateway_started_at"] = s.g.started.UTC().Format(time.RFC3339)
		data["gateway_uptime_seconds"] = int64(now.Sub(s.g.started) / time.Second)
	}
	if !s.registeredAt.IsZero() {
		data["irc_registered_at"] = s.registeredAt.UTC().Format(time.RFC3339)
		data["irc_session_seconds"] = int64(now.Sub(s.registeredAt) / time.Second)
	}
	var boot unix.Timespec
	if unix.ClockGettime(unix.CLOCK_BOOTTIME, &boot) == nil {
		data["host_uptime_seconds"] = boot.Sec
	}
	if !s.lastPong.IsZero() {
		data["irc_round_trip_ms"] = s.latency.Milliseconds()
		data["irc_latency_measured_at"] = s.lastPong.UTC().Format(time.RFC3339)
	}
	if s.g.Config.Bouncer != nil {
		data["gateway_peer"] = "ZNC"
		data["upstream"] = "unknown"
		if !s.upstream.at.IsZero() {
			data["upstream_observed_at"] = s.upstream.at.UTC().Format(time.RFC3339)
			if now.Sub(s.upstream.at) < 5*time.Minute {
				data["upstream"] = s.upstream.state
			}
		}
		if !s.upstream.signon.IsZero() {
			data["upstream_nick_signed_on_at"] = s.upstream.signon.UTC().Format(time.RFC3339)
		}
	} else {
		data["gateway_peer"] = "IRC server"
	}
	return v1.ToolResult{Status: "ok", Count: 1, Data: data}
}
