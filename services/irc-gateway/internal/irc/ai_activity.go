package irc

import (
	"crypto/rand"
	"time"

	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func (s *session) activity(q *question, name, summary string, e state.Event) {
	e.Component = "ai"
	e.Name = "ai." + name
	e.Summary = summary
	e.Actor = q.nick
	e.Channel = q.request.Channel
	e.RequestID = q.request.ID
	e.Connection = s.id
	if e.DurationMS == 0 {
		e.DurationMS = time.Since(q.started).Milliseconds()
	}
	if e.Level == "" {
		e.Level = "INFO"
	}
	// Public transcript text belongs only in the expiring body column.
	if e.Body != "" {
		e.Body = s.g.Trace.ChatText(e.Body)
	}
	s.g.Journal.Emit(e)
}

func (s *session) skipped(channel, nick, why string) {
	q := &question{nick: nick, started: time.Now(), request: v1.Request{ID: rand.Text(), Channel: channel}}
	s.activity(q, "skipped", why, state.Event{Outcome: "skipped", Direction: "in"})
}
func (s *session) cancelActivity(q *question, reason string) {
	s.closeModelRuns(q)
	s.activity(q, "cancelled", reason, state.Event{Outcome: "cancelled", Level: "WARN"})
	q.stop()
}
func (s *session) closeAI() {
	if s.ai == nil {
		return
	}
	for _, q := range s.ai.queue {
		s.cancelActivity(q, "IRC disconnected while the question was queued")
	}
	for _, q := range s.ai.active {
		s.cancelActivity(q, "IRC disconnected before the reply finished")
	}
}
func failureSummary(code string) string {
	switch code {
	case "provider_auth":
		return "OpenAI rejected the worker credentials"
	case "provider_limit":
		return "OpenAI reported a rate or quota limit"
	case "provider_configuration":
		return "OpenAI rejected the model or request settings"
	case "provider_refusal":
		return "OpenAI declined the request under its safety rules"
	case "provider_unavailable":
		return "OpenAI could not complete the request"
	case "question_too_long":
		return "The question exceeds the input budget"
	case "output_limit", "question_budget_exhausted":
		return "The question reached its output budget before the answer was complete"
	case "math_unverified":
		return "No verified calculation was available"
	case "incomplete_answer":
		return "OpenAI returned an incomplete or unreadable answer"
	case "worker_unavailable":
		return "The AI worker was unreachable or returned an invalid response"
	default:
		return "The AI request failed"
	}
}
