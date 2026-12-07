package openai

import (
	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"
	"lolo.local/ai-worker/internal/features/suno"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"strings"
)

func advertised(grants toolspec.Grants, youtubeEnabled bool, q v1.Request) []responses.ToolUnionParam {
	var specs []toolspec.Definition
	for _, d := range toolspec.All {
		if d.Name == toolspec.HostImage.Name && (!q.OwnerBudget || !q.HostShell || !grants.Has(toolspec.HostBash.Name, "")) {
			continue
		}
		if d.Name == toolspec.AddressReply.Name && !q.ResolveRecipient {
			continue
		}
		if !youtubeEnabled && (d.Name == toolspec.YouTubeLookup.Name || d.Name == toolspec.YouTubeComments.Name || d.Name == toolspec.YouTubeSearch.Name) {
			continue
		}
		if d.Name == toolspec.Song.Name && !suno.Connected() {
			continue
		}
		if !grants.Has(d.Name, "") {
			continue
		}
		specs = append(specs, effectiveDefinition(d, grants, q))
	}
	available := schemaTools(specs)
	for i, tool := range available {
		f := tool.OfFunction
		properties := f.Parameters["properties"].(map[string]any)
		ops := grants[f.Name]
		var operationField string
		choices := ops
		switch f.Name {
		case toolspec.MarketData.Name, toolspec.TradingGame.Name, toolspec.FeedWatches.Name, toolspec.Reports.Name, toolspec.Reminders.Name, toolspec.Files.Name, toolspec.Notes.Name, toolspec.ChannelRules.Name, toolspec.PageStatus.Name:
			operationField = "action"
		case toolspec.History.Name:
			operationField = "scope"
		case toolspec.Botbin.Name:
			operationField = "purpose"
		case toolspec.Python.Name:
			operationField = "mode"
		case toolspec.Page.Name:
			operationField = "mode"
			choices = nil
			if grants.Has(f.Name, "basic") {
				choices = append(choices, "metadata", "raw", "fetch")
			}
			if grants.Has(f.Name, "rendered") {
				choices = append(choices, "render", "inspect", "scroll", "expand", "screenshot", "pdf")
			}
		case toolspec.Preferences.Name:
			properties["action"] = map[string]any{"type": "string", "enum": []string{"list", "set", "remove"}}
			if !grants.Has(f.Name, "others") {
				properties["nick"] = map[string]any{"type": "string", "enum": []string{""}, "description": "The current speaker only."}
			}
		case toolspec.Image.Name:
			for name, options := range toolspec.ImageChoices {
				properties[name] = map[string]any{"type": "string", "description": toolspec.Image.Fields[name], "enum": options}
			}
		}
		if operationField != "" {
			properties[operationField] = map[string]any{"type": "string", "description": specs[i].Fields[operationField], "enum": choices}
		} else if len(ops) > 0 {
			f.Description = sdk.String(f.Description.Or("") + " Permitted operations: " + strings.Join(ops, ", ") + ".")
		}
		if q.InspectionOnly && len(specs[i].ReadOnlyActions) > 0 {
			allowed := specs[i].ReadOnlyActions
			if operationField == "action" {
				allowed = choices
			}
			properties["action"] = map[string]any{"type": "string", "enum": allowed}
		}
	}
	return available
}

// Keep compatibility variants consistent between advertisement and execution.
func effectiveDefinition(d toolspec.Definition, grants toolspec.Grants, q v1.Request) toolspec.Definition {
	d = baseDefinition(d, grants, q)
	if q.OwnerUserTargets {
		d = toolspec.WithUserTarget(d)
	}
	return d
}

func baseDefinition(d toolspec.Definition, grants toolspec.Grants, q v1.Request) toolspec.Definition {
	switch {
	case d.Name == toolspec.RoleChange.Name && q.ChannelAdminScopes:
		return toolspec.ScopedRoleChange
	case d.Name == toolspec.Notes.Name && q.NetworkPersonalNotes:
		return toolspec.NetworkNotes
	case d.Name == toolspec.TradingGame.Name && !q.TradingOrderTerms:
		return toolspec.BasicTradingGame
	case d.Name == toolspec.CreateGame.Name && q.ChannelContext:
		return toolspec.GameWithImages
	case d.Name == toolspec.HostBash.Name:
		return toolspec.HostToolDefinition(q.HostActions, q.HostShell)
	case d.Name == toolspec.PublishPage.Name && q.BrowserPages:
		return toolspec.BrowserPage
	case d.Name == toolspec.Reports.Name && q.BatchReportClose:
		return toolspec.BatchReports
	case d.Name == toolspec.History.Name && q.ChannelContext:
		return toolspec.ContextHistory
	case d.Name == toolspec.History.Name && !q.HistoryPaging:
		return toolspec.LegacyHistory
	case d.Name == toolspec.Page.Name && grants.Has(d.Name, "rendered"):
		return toolspec.PageTab
	default:
		return d
	}
}
