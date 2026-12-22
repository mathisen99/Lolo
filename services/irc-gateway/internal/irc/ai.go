package irc

import (
	"context"
	"fmt"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
	"time"
)

type question struct {
	ownerVerified      bool
	tradeAccount       string
	tradeIdentityKnown bool

	usedNetworkAdmin  bool
	usedOwnerTarget   bool
	newTraderNicks    []string
	newTrader         bool
	tradeRiskNotices  []string
	marketCredits     []string
	recalled          []v1.Line
	approvalReceipt   string
	approvalTag       string
	gameNumber        int64
	page              *state.PageRequest
	hostCalls         map[string]bool
	recipientMask     string
	membersAtAsk      map[string]string
	models            *questionModels
	request           v1.Request
	key, mask, nick   string
	room              *channelInfo
	started           time.Time
	collectUntil      time.Time
	followupIDs       map[string]bool
	ctx               context.Context
	stop              context.CancelFunc
	lines             []string
	sent              int
	awaiting          bool
	timedOut          bool
	pasteURL          string
	knownLinks        []string
	sourceURLs        []string
	artifactURLs      []string
	revisionCommitted bool
	pasteAttempted    bool
	executions        map[string]execution
	whoisTargets      []string
	explicitMasks     map[string]string
	uses              []toolUse
	toolCount         int
	generated         bool
	outboundID        string
	progress          progressState

	scrimshawAttempted bool
	scrimshawURL       string
}
type completion struct {
	id    string
	reply v1.Reply
	err   error
}

const maxActiveQuestions = 2

type aiSession struct {
	ctx           context.Context
	active        map[string]*question // keyed by request ID
	queue         []*question
	events        chan completion
	lastPrune     time.Time
	loadedPages   bool
	readyPages    []state.PageRequest
	nextPageCheck time.Time
}

func newAI(ctx context.Context) *aiSession {
	return &aiSession{ctx: ctx, active: map[string]*question{}, events: make(chan completion, 8)}
}

func (q *question) undecided() bool { return q.request.Participation && q.models == nil }

// Transport failures are machine notices. Only model replies enter the conversation.
func (s *session) statusNotice(q *question, code string) {
	if q.undecided() {
		return
	}
	if !statusCode.MatchString(code) {
		code = "unavailable"
	}
	select {
	case s.w.outgoing <- "NOTICE " + q.request.Channel + " :" + q.nick + ": [" + code + "]":
	default:
	}
}

func (s *session) current(q *question) bool {
	if s.info[q.key] != q.room || s.members[q.key][s.fold(q.nick)] != q.mask {
		return false
	}
	role, err := s.g.DB.ChannelRole(q.mask, q.key)
	// A claim made after queueing cannot promote an earlier mention.
	if role == "owner" && q.request.Participation && !q.ownerVerified {
		return false
	}
	if err != nil || role == "ignored" || (q.ownerVerified || q.usedOwnerTarget) && role != "owner" || q.usedNetworkAdmin && role != "owner" && role != "admin" {
		return false
	}
	for _, nick := range q.whoisTargets {
		if !s.whoisAllowed(q, nick) {
			return false
		}
	}
	if q.recipientMask != "" && !s.recipientCurrent(q) {
		return false
	}
	if len(q.uses) == 0 {
		return true
	}
	policy, err := s.g.DB.ToolPolicy()
	if err != nil {
		return false
	}
	for _, u := range q.uses {
		effective := role
		if u.networkScope && effective == toolspec.ChannelAdmin {
			effective = "normal"
		}
		if !policy.Allows(effective, u.name, u.op) && !(q.page != nil && u.name == pageAction(*q.page) && s.approvedPageAllowed(q, policy)) {
			return false
		}
	}
	return true
}
func (s *session) replySettings(q *question) (v1.Facts, error) {
	prefs, err := s.g.DB.ReplyPreferences(q.ctx, q.mask)
	if err != nil {
		return v1.Facts{}, err
	}
	role, err := s.g.DB.Role(q.mask)
	if err != nil {
		return v1.Facts{}, err
	}
	facts := v1.Facts{ReplyPreferences: prefs, ChannelRulesExempt: role == "owner"}
	if !facts.ChannelRulesExempt {
		facts.ChannelRules, err = s.g.DB.ChannelRules(q.ctx, q.key)
	}
	return facts, err
}

func (s *session) startQuestions() {
	a := s.ai
	kept := a.queue[:0]
	for _, q := range a.queue {
		if q.ctx.Err() != nil || q.request.ModelDefault != nil && time.Since(q.started) > v1.RequestTimeout {
			q.stop()
			if a.ctx.Err() == nil && s.current(q) {
				s.statusNotice(q, "queue_timeout")
			}
			s.activity(q, "expired", "The question expired in the queue", state.Event{Level: "WARN", Outcome: "expired"})
			continue
		}
		if len(a.active) >= maxActiveQuestions || time.Now().Before(q.collectUntil) || s.waitingForOwner(q) {
			kept = append(kept, q)
			continue
		}
		if !s.current(q) {
			s.cancelActivity(q, "The asker or channel is no longer available for this reply")
			continue
		}
		// A queued status is obsolete as soon as this request starts, even if
		// its packet is waiting for the rate-limited IRC writer.
		if q.progress.queued && q.progress.cancel != nil {
			q.progress.cancel()
		}
		if q.page != nil {
			if !s.pageAudience(*q.page) || s.g.DB.StartPageBuild(*q.page, q.request.ID, time.Now()) != nil {
				s.cancelActivity(q, "Approved page could not start for this audience")
				continue
			}
		}
		facts, err := s.replySettings(q)
		if err != nil {
			s.activity(q, "failure", "Could not read reply settings", state.Event{Level: "ERROR", Outcome: "storage_unavailable"})
			s.statusNotice(q, "settings_unavailable")
			q.stop()
			continue
		}
		facts.Network, facts.Now = s.network(), localNow(time.Now())
		q.request.Facts = facts
		var prior *v1.Attempt
		flush, cancel := context.WithTimeout(q.ctx, 250*time.Millisecond)
		err = s.g.Journal.Flush(flush)
		cancel()
		if err == nil {
			prior, err = s.g.DB.PreviousFailure(q.ctx, q.request.Channel, q.mask, q.request.ID, time.Now())
		}
		if err == nil {
			q.request.Facts.PreviousFailure = prior
		} else {
			s.activity(q, "context_warning", "Prior answer status unavailable", state.Event{Outcome: "storage_unavailable"})
		}
		s.advertiseTools(q)
		q.request.ReplyBytes = s.limit(q)
		if q.room.history == nil {
			// A durable approval can resume before the first chat on a new IRC connection.
			now := time.Now()
			q.room.history = s.recentHistory(q.key, q.request.Ask.MessageID, now, now)
		}
		if q.page != nil {
			q.request.Facts.ApprovedPage = q.page.Brief
			if q.page.Target != "" {
				q.request.Facts.ApprovedPage = "Revise " + q.page.Target + " in place. Approved changes: " + q.page.Brief
			}
		} else {
			q.request.MentionedMembers = s.mentionedMembers(q)
			historyBytes := 4096
			if q.request.ChannelContext {
				historyBytes = v1.ChannelHistoryBytes
			}
			q.request.History = q.room.history.Select(time.Now(), q.started, q.request.Ask.MessageID, historyBytes)
			s.includeParent(q)
		}
		a.active[q.request.ID] = q
		s.activity(q, "generating", "Requested an answer from the AI worker", state.Event{Detail: fmt.Sprintf("Context: %d recent channel lines", len(q.request.History)), Outcome: "generating"})
		s.generate(q)

	}
	clear(a.queue[len(kept):])
	a.queue = kept
}
func (s *session) finish(q *question) {
	s.closeModelRuns(q)
	q.stop()
	delete(s.ai.active, q.request.ID)
}
func (s *session) closeModelRuns(q *question) {
	if q.page != nil {
		if err := s.g.DB.EndPageBuild(q.page.ID, q.request.ID, v1.PageURL(q.pasteURL)); err != nil {
			s.g.log(s.id, "WARN", "page.settlement", "Could not record final page build status")
		}
	}
	if q.models != nil {
		_, _ = s.g.DB.Exec("UPDATE agent_runs SET status='interrupted' WHERE request=? AND status='running'", q.request.ID)
	}
}

// Invalidate requests while the session loop processes membership changes.
func (s *session) checkAudience() {
	if s.ai == nil {
		return
	}
	kept := s.ai.queue[:0]
	for _, q := range s.ai.queue {
		if s.current(q) {
			kept = append(kept, q)
		} else {
			s.cancelActivity(q, "The asker is no longer eligible for this queued request")
		}
	}
	clear(s.ai.queue[len(kept):])
	s.ai.queue = kept
	for _, q := range s.ai.active {
		if !s.current(q) {
			s.cancelActivity(q, "The asker or intended recipient left, changed identity, or became ineligible")
			delete(s.ai.active, q.request.ID)
		}
	}
}

func (s *session) generate(q *question) {
	request := q.request
	go func() {
		reply, err := s.g.Worker.Generate(q.ctx, request)
		select {
		case s.ai.events <- completion{id: request.ID, reply: reply, err: err}:
		case <-q.ctx.Done():
		}
	}()
}
