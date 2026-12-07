package irc

import (
	"encoding/json"
	"time"

	v1 "lolo.local/contracts/v1"
)

func (s *session) usageTool(q *question, c v1.ToolCall) v1.ToolResult {
	var args map[string]string
	if json.Unmarshal(c.Arguments, &args) != nil || len(args) != 3 {
		return v1.ToolResult{Status: "invalid_arguments"}
	}
	if q.mask == "" {
		return v1.ToolResult{Status: "identity_unavailable"}
	}
	mask := q.mask
	subject := args["subject"]
	switch c.Operation {
	case "self":
		if subject != "self" && s.fold(subject) != s.fold(q.nick) {
			return v1.ToolResult{Status: "invalid_subject"}
		}
	case "others":
		role, err := s.g.DB.Role(q.mask)
		if err != nil || role != "owner" {
			return v1.ToolResult{Status: "not_permitted"}
		}
		if subject == "everyone" {
			mask = ""
		} else {
			target, _ := s.ownerTarget(q, subject)
			mask = target.mask
			if mask == "" {
				return v1.ToolResult{Status: "identity_unavailable"}
			}
		}
	default:
		return v1.ToolResult{Status: "not_permitted"}
	}
	now := time.Now()
	loc, _ := location("")
	from := time.Unix(0, 0)
	var err error
	latest := args["from"] == "last_request"
	if args["from"] != "start" && !latest {
		from, err = boundary(args["from"], loc, now)
		if err != nil {
			return v1.ToolResult{Status: "invalid_date"}
		}
	}
	through, err := boundary(args["through"], loc, now)
	if err != nil || !through.AddDate(0, 0, 1).After(from) {
		return v1.ToolResult{Status: "invalid_date"}
	}
	r, err := s.g.DB.Spending(mask, from, through.AddDate(0, 0, 1), q.request.ID, latest)
	if err != nil {
		return v1.ToolResult{Status: "usage_unavailable"}
	}
	return v1.ToolResult{Status: "ok", Count: len(r.Activities), Data: map[string]any{
		"subject": subject, "from": args["from"], "through": args["through"], "timezone": v1.DefaultZone, "ledger": r,
		"basis": "Published OpenAI list USD for reported usage. Reasoning is included in output; cache reads and writes are included in input. Unknown or pending charges are excluded. Browserbase Free fetches and observed session time use the shared free allowance. Local Python and self-hosted Botbin have no assigned API fee. Function calls count separately from provider operations. The current question is excluded.",
	}}
}
