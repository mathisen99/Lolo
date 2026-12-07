package irc

import (
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

// Scope receipts are diagnostic. Only the normal execute path can mutate state.
func (s *session) actionScopeResult(j toolJob) {
	c, q := j.call, j.q
	spec, ok := toolspec.Find(c.Name)
	if !ok || (!spec.Gateway && c.Name != toolspec.HostImage.Name) || (!spec.Mutation && !(q.request.OwnerUserTargets && toolspec.UserTarget(c.Name))) || q.request.ToolAccess == nil ||
		!q.request.ToolAccess.Has(c.Name, "") || !s.grants(q).Has(c.Name, "") {
		j.reply <- v1.ToolResult{Status: "not_permitted"}
		return
	}
	switch c.Status {
	case "ok", v1.ExplicitRequestRequired, v1.ActionCheckOutputLimit, v1.ActionCheckUnavailable:
	default:
		j.reply <- v1.ToolResult{Status: "invalid_arguments"}
		return
	}
	if !v1.ValidActionScopeReason(c.Detail) {
		j.reply <- v1.ToolResult{Status: "invalid_arguments"}
		return
	}
	s.activity(q, "authorization", "Scope check for "+c.Name, state.Event{Outcome: c.Status, Detail: c.Detail})
	j.reply <- v1.ToolResult{Status: "ok"}
}
