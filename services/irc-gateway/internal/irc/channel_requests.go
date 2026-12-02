package irc

import (
	v1 "lolo.local/contracts/v1"
	"time"
)

// Keep one IRC command in flight per channel. Multiple model requests can await
// the same acknowledgement; a later opposite request supersedes earlier waiters.
type channelRequest struct {
	sent, wanted bool
	waiters      []toolJob
}

func (s *session) channelReceipts(jobs []toolJob, status, detail string) {
	for _, j := range jobs {
		s.toolDone(j, v1.ToolResult{Status: status, Data: detail})
	}
}
func (s *session) requestChannel(ch string, join bool, jobs ...toolJob) {
	key := s.fold(ch)
	if join && !s.allowsChannel(ch) {
		s.channelReceipts(jobs, "not_permitted", "Channel outside network policy")
		return
	}
	if pending, ok := s.pending[key]; ok {
		if pending.wanted != join {
			s.channelReceipts(pending.waiters, "superseded", ch)
			pending.waiters = nil
		}
		pending.wanted = join
		pending.waiters = append(pending.waiters, jobs...)
		s.pending[key] = pending
		return
	}
	_, present := s.members[key]
	if present == join {
		s.channelReceipts(jobs, "ok", "Channel already in requested state: "+ch)
		return
	}
	s.pending[key] = channelRequest{sent: join, wanted: join, waiters: jobs}
	if join {
		s.w.send("JOIN " + ch)
	} else {
		s.w.send("PART " + ch)
	}
}
func (s *session) channelResult(ch string, join, succeeded bool, detail string) bool {
	key := s.fold(ch)
	req, ok := s.pending[key]
	if !ok || req.sent != join {
		return true
	}
	delete(s.pending, key)
	if req.wanted == join {
		status := "ok"
		if !succeeded {
			status = "irc_rejected"
		}
		s.channelReceipts(req.waiters, status, detail)
		return true
	}
	if !succeeded {
		s.channelReceipts(req.waiters, "ok", "Channel already in requested state: "+ch)
		return true
	}
	s.requestChannel(ch, req.wanted, req.waiters...)
	return false
}
func (s *session) expireChannelWaiters(now time.Time) {
	for key, p := range s.pending {
		kept := p.waiters[:0]
		for _, j := range p.waiters {
			if j.ctx.Err() != nil || j.q.ctx.Err() != nil || now.Sub(j.start) > 10*time.Second {
				s.toolDone(j, v1.ToolResult{Status: "ack_pending", Data: "Membership preference saved; no IRC acknowledgement yet."})
			} else {
				kept = append(kept, j)
			}
		}
		clear(p.waiters[len(kept):])
		p.waiters = kept
		s.pending[key] = p
	}
}

func (s *session) allowsChannel(ch string) bool {
	only := s.g.Config.OnlyChannel
	return only == "" || s.fold(ch) == s.fold(only)
}
