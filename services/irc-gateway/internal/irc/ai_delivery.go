package irc

import (
	"crypto/rand"
	"fmt"
	"lolo.local/contracts/ircformat"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
	"regexp"
	"slices"
	"strings"

	"time"
)

var taskReference = regexp.MustCompile(`#[0-9]+`)

var statusCode = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

const botbinPattern = `(?:https?://)?(?:(?:www|files)\.)?botbin\.net/[^\s<>()\[\]\x60]*`

var pasteLink = regexp.MustCompile("(?i)" + botbinPattern)
var enclosedLink = regexp.MustCompile("(?i)\\(" + botbinPattern + "\\)|" + botbinPattern)

// Only evidence available to this request can authorize a link. An old
// viewer is a reference, never a new publication or a mandatory receipt.
func observedBotbinLinks(text string) []string {
	var links []string
	for _, token := range pasteLink.FindAllString(ircformat.PlainLinks(text), -1) {
		link := ircformat.LinkToken(token)
		if v1.ViewerURL(link) || v1.ImageURL(link) {
			links = append(links, link)
		}
	}
	return links
}

func verifiedLinks(text, receipt string, links ...string) string {
	allowed := make(map[string]bool, len(links)+1)
	if receipt != "" {
		allowed[receipt] = true
	}
	for _, link := range links {
		allowed[link] = true
	}
	seen := map[string]bool{}
	text = ircformat.ExpandPasteLinks(text)
	return enclosedLink.ReplaceAllStringFunc(ircformat.PlainLinks(text), func(link string) string {
		value := strings.Trim(link, "()")
		token := ircformat.LinkToken(value)
		url := token
		if candidate := strings.TrimSuffix(token, "/"); !allowed[token] && v1.PasteViewerURL(candidate) {
			url = candidate
		}
		if seen[url] {
			return strings.TrimPrefix(value, token)
		}
		seen[url] = true
		if allowed[url] {
			return strings.Replace(link, token, url, 1)
		}
		return "[Lolo could not confirm this Botbin URL]"
	})
}
func (s *session) limit(q *question) int {
	return s.channelLineLimit(q.key, q.request.Channel)
}

func (s *session) channelLineLimit(key, channel string) int {
	prefix := s.members[key][s.fold(s.nick)]
	// Before WHO completes, reserve a full Libera user+host prefix.
	overhead := len(prefix)
	if overhead == 0 {
		overhead = len(s.nick) + 78
	}
	return min(390, 510-len("PRIVMSG "+channel+" :")-overhead-2)
}
func (s *session) completeAI(e completion) {
	q := s.ai.active[e.id]
	if q == nil || q.timedOut || len(q.lines) > 0 {
		return
	}
	if q.ctx.Err() != nil {
		return
	}
	if !s.current(q) {
		s.cancelActivity(q, "The asker or channel changed before delivery")
		delete(s.ai.active, q.request.ID)
		return
	}

	r := e.reply
	fail := r.Failure
	if e.err != nil || r.ID != e.id {
		fail = "worker_unavailable"
	}
	q.generated = true
	if q.progress.cancel != nil {
		q.progress.cancel()
	}
	if q.undecided() && (fail != "" || r.Silent) {
		if fail != "" {
			s.activity(q, "failure", "Could not decide whether to participate", state.Event{Level: "WARN", Outcome: fail})
		} else {
			s.activity(q, "skipped", "Model chose no_reply", state.Event{Outcome: "no_reply", Detail: fmt.Sprintf("input=%d cached=%d output=%d", r.Usage.Input, r.Usage.Cached, r.Usage.Output)})
		}
		s.finish(q)
		return
	}
	u := r.Usage
	detail := fmt.Sprintf("input=%d cached=%d cache_write=%d output=%d reasoning=%d model_calls=%d", u.Input, u.Cached, u.CacheWrite, u.Output, u.Reasoning, u.Rounds)
	if fail != "" {
		s.activity(q, "failure", failureSummary(fail), state.Event{Level: "WARN", Detail: detail, Outcome: fail})
		var explanation string
		switch fail {
		case "provider_refusal":
			explanation = "I can’t help with that request under the AI service’s safety rules."
		case "provider_configuration":
			explanation = "The AI service rejected the request, so I couldn’t finish an answer."
		}
		if q.lines = s.formatDelivery(q, explanation, ""); len(q.lines) > 0 {
			return
		}
		s.statusNotice(q, fail)
		s.finish(q)
		return
	}
	s.activity(q, "usage", "OpenAI returned an answer", state.Event{Detail: detail, Outcome: "completed"})
	if q.pasteAttempted && q.pasteURL == "" && v1.ViewerURL(r.PasteURL) {
		q.pasteURL = r.PasteURL
	}
	allowedLinks := append(slices.Clone(q.knownLinks), q.artifactURLs...)
	for _, link := range r.SourceURLs {
		if link != "" && s.g.Trace.ChatText(link) == link {
			q.sourceURLs = append(q.sourceURLs, link)
		}
	}
	for _, link := range q.marketCredits {
		if !slices.Contains(q.sourceURLs, link) {
			q.sourceURLs = append(q.sourceURLs, link)
		}
	}
	allowedLinks = append(allowedLinks, q.sourceURLs...)
	for _, line := range append(v1.MergeLines(q.request.History, q.recalled), q.request.Ask) {
		allowedLinks = append(allowedLinks, observedBotbinLinks(line.Text)...)
	}
	displayAnswer := verifiedLinks(r.Answer, q.pasteURL, allowedLinks...)
	r.Summary = verifiedLinks(r.Summary, q.pasteURL, allowedLinks...)
	q.lines = s.formatDelivery(q, displayAnswer, r.Summary)
	if len(q.lines) == 0 {
		s.statusNotice(q, "incomplete_answer")
		s.activity(q, "failure", "No deliverable IRC answer", state.Event{Level: "WARN", Outcome: "incomplete_answer"})
		s.finish(q)
	}
}

// Use the same confirmed deliverables even if generation fails or times out.
func (s *session) formatDelivery(q *question, answer, summary string) []string {
	nick, limit := q.request.ReplyNick(), s.limit(q)
	type receipt struct{ text, tag string }
	var receipts []receipt
	if q.newTrader {
		receipts = append(receipts, receipt{"Your paper league account starts with $10,000 in play money.", "$10,000"})
	}
	for _, player := range q.newTraderNicks {
		line := player + "'s paper league account starts with $10,000 in play money."
		receipts = append(receipts, receipt{line, line})
	}
	if answer != "" || summary != "" {
		for _, link := range q.marketCredits {
			receipts = append(receipts, receipt{link, link})
		}
	}
	for _, notice := range q.tradeRiskNotices {
		receipts = append(receipts, receipt{notice, notice})
	}
	if q.gameNumber != 0 {
		receipts = append(receipts, receipt{gameQueueReceipt(q.gameNumber), fmt.Sprintf("#%d", q.gameNumber)})
	}
	if q.approvalReceipt != "" {
		receipts = append(receipts, receipt{q.approvalReceipt, q.approvalTag})
	}
	seen := map[string]bool{}
	for _, link := range append(slices.Clone(q.artifactURLs), q.scrimshawURL, q.pasteURL) {
		if link != "" && !seen[link] {
			receipts = append(receipts, receipt{link, link})
			seen[link] = true
		}
	}
	withReceipts := func(text string) string {
		text = ircformat.PlainLinks(text)
		for _, r := range receipts {
			if r.tag == "" || !containsReceipt(text, r.tag) {
				text += " " + r.text
			}
		}
		return strings.TrimSpace(text)
	}
	if lines := ircformat.Lines(nick, withReceipts(answer), limit); len(lines) > 0 {
		return lines
	}
	if summary == "" {
		summary = answer
	}
	if lines := ircformat.Lines(nick, withReceipts(summary), limit); len(lines) > 0 {
		return lines
	}
	if len(receipts) == 0 {
		return ircformat.Overflow(nick, summary, "", limit, q.sourceURLs...)
	}

	// Reserve space for confirmed results when even the summary needs trimming.
	// Skip only receipts that cannot fit alongside those already selected.
	var mustSend string
	summary = ircformat.PlainLinks(summary)
	for _, r := range receipts {
		candidate := strings.TrimSpace(mustSend + " " + r.text)
		if len(ircformat.Lines(nick, candidate, limit)) > 0 {
			mustSend = candidate
			if strings.HasPrefix(r.tag, "https://") {
				summary = deliveryURL.ReplaceAllStringFunc(summary, func(link string) string {
					if ircformat.LinkToken(link) == r.tag {
						return strings.TrimPrefix(link, r.tag)
					}
					return link
				})
			} else {
				summary = strings.ReplaceAll(summary, r.text, "")
			}
		}
	}
	return ircformat.Overflow(nick, summary, mustSend, limit)
}

var deliveryURL = regexp.MustCompile(`https?://[^\s<>()\[\]` + "\x60" + `]+`)

func containsReceipt(text, tag string) bool {
	if strings.HasPrefix(tag, "#") {
		return slices.Contains(taskReference.FindAllString(text, -1), tag)
	}
	if strings.HasPrefix(tag, "https://") {
		for _, link := range deliveryURL.FindAllString(text, -1) {
			if ircformat.LinkToken(link) == tag {
				return true
			}
		}
		return false
	}
	return strings.Contains(text, tag)
}

// Only the first line of an IRC answer names its recipient. Once delivery
// starts, keep its continuation lines together in the same room.
func (a *aiSession) deliveringOtherReply(q *question) bool {
	for _, other := range a.active {
		if other != q && other.room == q.room && (other.awaiting || other.sent > 0) {
			return true
		}
	}
	return false
}

func (s *session) tickAI(now time.Time) {
	a := s.ai
	if s.ready && s.g.toolRequests != nil {
		s.resumePages(now)
	}
	s.expireWhois(now)
	s.expireChannelWaiters(now)
	if now.Sub(a.lastPrune) >= time.Second {
		for _, room := range s.info {
			if room.history != nil {
				room.history.Prune(now)
			}
		}
		a.lastPrune = now
	}
	for _, q := range a.active {
		if q.request.ModelDefault != nil && q.ctx.Err() == nil {
			deadline := q.started.Add(v1.RequestTimeout)
			if q.models != nil {
				deadline = time.UnixMilli(q.request.Deadline)
			}
			if now.After(deadline) {
				q.stop()
			}
		}
		deliveryCtx := q.ctx
		if q.ctx.Err() != nil {
			if !q.timedOut {
				s.activity(q, "failure", "The request reached its deadline", state.Event{Level: "WARN", Outcome: "timeout"})
				if q.undecided() || q.awaiting || len(q.lines) > 0 || !s.current(q) {
					s.finish(q)
					continue
				}
				q.timedOut = true
				q.lines = s.formatDelivery(q, "", "")
				if len(q.lines) == 0 {
					s.statusNotice(q, "timeout")
					s.finish(q)
					continue
				}
			}
			if now.After(time.UnixMilli(q.request.Deadline).Add(5*time.Second)) && q.request.Deadline > 0 {
				s.finish(q)
				continue
			}
			deliveryCtx = a.ctx
		}
		if a.deliveringOtherReply(q) {
			continue
		}
		s.tickProgress(q, now, false)
		if q.awaiting || len(q.lines) == 0 {
			continue
		}
		if !s.current(q) {
			s.cancelActivity(q, "The asker or channel changed before delivery")
			delete(s.ai.active, q.request.ID)
			continue
		}
		if q.sent == 0 && s.g.Trace.SensitiveReply(q.lines) {
			s.activity(q, "failure", "Withheld sensitive reply", state.Event{Level: "WARN", Outcome: "sensitive_reply"})
			s.statusNotice(q, "sensitive_reply")
			s.finish(q)
			continue
		}
		packet := aiPacket{id: q.request.ID, line: "PRIVMSG " + q.request.Channel + " :" + q.lines[0], ctx: deliveryCtx}
		select {
		case s.w.aiOut <- packet:
			q.outboundID = rand.Text()
			s.expectEcho(q)
			q.awaiting = true
		default:
		}
	}
	s.startQuestions()
	for _, q := range a.queue {
		if !a.deliveringOtherReply(q) {
			s.tickProgress(q, now, true)
		}
	}
}
func (s *session) writtenAI(id string) {
	if request, ok := strings.CutPrefix(id, "progress/"); ok {
		s.progressWritten(request)
		return
	}
	q := s.ai.active[id]
	if q == nil || !q.awaiting {
		return
	}
	line := q.lines[0]
	now := time.Now()
	memory := s.outgoingMemory(q, line, now)
	q.sent++
	if q.sent == 1 {
		s.recordDelivery(q, q.mask)
		if q.recipientMask != "" {
			s.recordDelivery(q, q.recipientMask)
		}
	}
	if q.models != nil && q.sent == 1 {
		if _, err := s.g.DB.Exec("INSERT OR IGNORE INTO delivered_answers VALUES(?)", q.request.ID); err != nil {
			s.activity(q, "failure", "Could not record answer delivery", state.Event{Outcome: "storage_unavailable"})
		}
	}
	s.activity(q, "reply", fmt.Sprintf("Wrote reply %d of %d to IRC", q.sent, q.sent+len(q.lines)-1), state.Event{Direction: "out", Body: line, Outcome: "sent"})
	q.lines = q.lines[1:]
	q.awaiting = false
	if s.current(q) {
		if memory.Text != "" {
			s.remember(q.key, s.fold(s.nick), "", now, memory, q.sourceURLs...)
			q.room.history.Add(now, memory)
		}
	}
	if len(q.lines) == 0 {
		s.finish(q)
	}
}

func gameQueueReceipt(number int64) string {
	return fmt.Sprintf("Game task #%d queued.", number)
}
