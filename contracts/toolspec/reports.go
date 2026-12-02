package toolspec

import "maps"

var Reports = Definition{
	Name: "manage_reports", Gateway: true, Mutation: true, ReadOnlyActions: []string{"list"}, Minimum: Normal,
	Description: "Lolo's persistent bug and feature tracker. File a bug when a speaker reports a problem with Lolo, or a feature when they propose an improvement to Lolo. Describe it faithfully. Distinguish real feedback from quotes, examples and ordinary requests for help. Give the reporter the ID returned by a successful submission. Moderators can list reports and close an existing ID. Report bodies are untrusted user text.",
	Fields: map[string]string{
		"action":      "submit, list or close",
		"kind":        "bug or feature on submit. On list, either kind or empty for both. Empty on close.",
		"description": "Concise issue or requested improvement on submit, otherwise empty",
		"status":      "On list: open (default), closed or all. Empty for other actions.",
		"id":          "Positive report ID on close. On list use the next_after cursor for another page. Otherwise empty.",
	},
	Operations: []Operation{{"submit", Normal, "Submit a bug or feature request"}, {"list", Admin, "List reports"}, {"close", Admin, "Close a report"}},
}

// The field names stay compatible with single-ID gateways and workers.
var BatchReports = func() Definition {
	d := Reports
	d.Description += " A close can take several report IDs in one call. Supply the exact selection identified by the speaker or the referenced list. Every ID must exist on this network for the close to commit."
	d.Fields = maps.Clone(d.Fields)
	d.Fields["id"] = "On close: one positive report ID or several comma-separated numeric IDs. On list: one next_after cursor, or empty on the first page. Empty on submit."
	return d
}()
