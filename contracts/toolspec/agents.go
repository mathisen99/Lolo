package toolspec

import "slices"

var Delegate = Definition{Name: "delegate", Minimum: Normal, Description: "Assign a focused research or verification task to a private agent. Independent calls can run in parallel. Inspect returned findings before deciding the next step. Default autonomous model is Luna. Include only evidence needed for this task.", Fields: map[string]string{"task": "Focused task with any necessary public evidence", "model": "Exact supported model ID or empty for Luna", "effort": "Supported reasoning effort or empty for medium"}, AllowEmpty: []string{"model", "effort"}}
var ModelInfo = Definition{Name: "model_info", Minimum: Normal, Gateway: true, Description: "Look up the actual running models and efforts, default, own available grants, and agents or cost of this or an earlier question in this channel.", Fields: map[string]string{"answer": "current, previous (selected user's previous answer), latest_channel (latest answer to anyone), or a specific question ID", "nick": "Empty for the asker; owner may inspect a known user's model grants and previous answer."}}
var ModelSettings = Definition{Name: "model_settings", Minimum: OwnerOnly, Gateway: true, Mutation: true, Description: "Change the persistent default model or grant/revoke an allowance for a named IRC identity. Manual grants are used on request; automatic grants apply to upcoming questions. A default authorizes only the main answer.", Fields: map[string]string{"action": "default, grant, or revoke", "nick": "Target nick for grant/revoke, empty for default", "model": "Exact model ID", "effort": "Reasoning effort; empty means medium", "questions": "Positive question count for grant, empty otherwise", "mode": "manual or auto for grant, empty otherwise"}, Choices: map[string][]string{"action": {"default", "grant", "revoke"}}}

// ReviewGrants preserves lookup capabilities and restricts mixed tools to their inspection actions.
func ReviewGrants(g Grants) Grants {
	out := Grants{}
	for _, d := range All {
		ops, ok := g[d.Name]
		if !ok || (d.Mutation && len(d.ReadOnlyActions) == 0) {
			continue
		}
		out[d.Name] = ops
		if d.Mutation && len(d.Operations) > 0 {
			var allowed []string
			for _, op := range ops {
				if slices.Contains(d.ReadOnlyActions, op) {
					allowed = append(allowed, op)
				}
			}
			// Some operations select a target (e.g. self/others), independently of the action.
			if slices.ContainsFunc(d.Operations, func(op Operation) bool { return slices.Contains(d.ReadOnlyActions, op.Name) }) {
				if len(allowed) == 0 {
					delete(out, d.Name)
				} else {
					out[d.Name] = allowed
				}
			}
		}
	}
	return out
}

func (d Definition) AllowsInspection(action string) bool {
	return !d.Mutation || slices.Contains(d.ReadOnlyActions, action)
}

func ChildTool(name, op string, nested bool) bool {
	if name == Delegate.Name {
		return nested
	}
	if name == Python.Name {
		return op == "offline"
	}
	return slices.Contains([]string{MarketData.Name, NewsArchive.Name, Search.Name, Source.Name, Page.Name, Transcript.Name, Attachment.Name, YouTubeSearch.Name, YouTubeLookup.Name, YouTubeComments.Name}, name)
}
func ResearchGrants(g Grants, nested bool) Grants {
	out := Grants{}
	for name, ops := range g {
		if len(ops) == 0 && ChildTool(name, "", nested) {
			out[name] = []string{}
		}
		for _, op := range ops {
			if ChildTool(name, op, nested) {
				out[name] = append(out[name], op)
			}
		}
	}
	return out
}
