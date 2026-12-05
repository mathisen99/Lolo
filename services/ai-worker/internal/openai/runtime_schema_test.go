package openai

import (
	"encoding/json"
	"lolo.local/ai-worker/internal/features/channelreply"
	v1 "lolo.local/contracts/v1"
	"slices"
	"strings"
	"testing"

	"lolo.local/contracts/toolspec"
)

func TestOwnerHostToolVisibility(t *testing.T) {
	p := toolspec.Policy{toolspec.HostBash.Name: toolspec.Normal}
	check := func(scope string, g toolspec.Grants, hasHost bool) {
		t.Helper()
		b, err := json.Marshal(advertised(g, false, v1.Request{HistoryPaging: true}))
		if err != nil || strings.Contains(string(b), toolspec.HostBash.Name) != hasHost {
			t.Fatalf("wrong tool visibility (%s)", scope)
		}
	}
	for _, r := range []string{"normal", "admin", "owner"} {
		check(r, p.Grants(r), r == "owner")
	}
	check("subagent", toolspec.ResearchGrants(p.Grants("owner"), true), false)
	check("explanation", toolspec.ReviewGrants(p.Grants("owner")), false)
	b, err := json.Marshal(schemaTools(toolspec.Legacy))
	if err != nil || strings.Contains(string(b), toolspec.HostBash.Name) {
		t.Fatal("legacy schema")
	}
}

func TestOwnerBashTakesOnlyCommand(t *testing.T) {
	spec := toolspec.HostBash
	if len(spec.Fields) != 1 || spec.Fields["command"] == "" || changesState(spec, nil) {
		t.Fatalf("expected a direct Bash call: %+v", spec)
	}
}

func TestOwnerShellRequiresGatewaySupportAndAnActionCheck(t *testing.T) {
	grants := toolspec.Policy{}.Grants("owner")
	for _, supported := range []bool{false, true} {
		tools := advertised(grants, false, v1.Request{HostActions: true, HostShell: supported})
		for _, tool := range tools {
			if tool.OfFunction.Name != toolspec.HostBash.Name {
				continue
			}
			fields := tool.OfFunction.Parameters["properties"].(map[string]any)
			actions := fields["action"].(map[string]any)["enum"].([]string)
			if slices.Contains(actions, "shell") != supported {
				t.Fatal(actions, supported)
			}
		}
	}
	if !changesState(toolspec.HostShell, json.RawMessage(`{"action":"shell"}`)) ||
		changesState(toolspec.HostShell, json.RawMessage(`{"action":"diagnostics"}`)) {
		t.Fatal("wrong owner command authorization")
	}
}

func TestToolDescriptionsReflectEffectivePermissions(t *testing.T) {
	for _, role := range []string{"owner", "normal"} {
		grants := toolspec.Policy{toolspec.Page.Name: toolspec.Off}.Grants(role)
		descriptions := map[string]string{}
		for _, tool := range advertised(grants, false, v1.Request{HostActions: true}) {
			f := tool.OfFunction
			descriptions[f.Name] = f.Description.Or("")
		}
		if descriptions[toolspec.Page.Name] != "" || strings.Contains(descriptions[toolspec.Python.Name], "Permitted operations") {
			t.Fatal(descriptions)
		}
		want := "Permitted operations: self."
		if role == "owner" {
			want = "Permitted operations: self, others."
		}
		if !strings.HasSuffix(descriptions[toolspec.Spending.Name], want) {
			t.Fatal(descriptions[toolspec.Spending.Name])
		}
	}
}

func TestNotesReadsDoNotRequireActionApproval(t *testing.T) {
	for _, tc := range []struct {
		action string
		writes bool
	}{{"list", false}, {"find", false}, {"save", true}, {"update", true}, {"forget", true}} {
		args, _ := json.Marshal(map[string]string{"action": tc.action})
		if changesState(toolspec.Notes, args) != tc.writes {
			t.Fatal(tc)
		}
	}
}

func TestNetworkNotesRequireGatewaySupport(t *testing.T) {
	grants := toolspec.Grants{toolspec.Notes.Name: {"list", "find"}}
	for _, supported := range []bool{false, true} {
		tools := advertised(grants, false, v1.Request{NetworkPersonalNotes: supported})
		fields := tools[0].OfFunction.Parameters["properties"].(map[string]any)
		if _, ok := fields["channel"]; ok != supported {
			t.Fatalf("channel filter advertised with gateway support %t: %v", supported, fields)
		}
	}
}

func TestChannelPromptUsesAvailableCapabilities(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		grants := toolspec.Grants{}
		if enabled {
			grants[toolspec.Python.Name] = []string{"offline"}
			grants[toolspec.Botbin.Name] = []string{"overflow"}
		}
		parts, ok := channelreply.Prompt(v1.Request{ToolAccess: &grants})
		if !ok || strings.Contains(parts.Guidance, "attributing a result to Python") != enabled ||
			strings.Contains(parts.Guidance, "Use an available paste") != enabled {
			t.Fatal(parts.Guidance)
		}
		if strings.Contains(parts.Guidance, toolspec.CreateGame.Description) {
			t.Fatal("tool descriptions belong in the callable schema")
		}
	}
}

func TestHostImageRequiresOwnerShellAndPublisherGrants(t *testing.T) {
	policy := toolspec.Policy{toolspec.HostImage.Name: toolspec.Normal}
	for _, role := range []string{"normal", "admin", "owner"} {
		grants := policy.Grants(role)
		for _, shell := range []bool{false, true} {
			q := v1.Request{OwnerBudget: role == "owner", HostShell: shell}
			b, err := json.Marshal(advertised(grants, false, q))
			if err != nil || strings.Contains(string(b), toolspec.HostImage.Name) != (shell && role == "owner") {
				t.Fatal(role, shell, err)
			}
		}
	}
	owner := policy.Grants("owner")
	if toolspec.ResearchGrants(owner, true).Has(toolspec.HostImage.Name, "") || toolspec.ReviewGrants(owner).Has(toolspec.HostImage.Name, "") {
		t.Fatal("image publication outside main task")
	}
}
