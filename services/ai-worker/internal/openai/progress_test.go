package openai

import (
	"encoding/json"
	"strings"
	"testing"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
)

func TestProgressFactsKeepSharedLinkSeparateFromSearch(t *testing.T) {
	const file = "https://files.botbin.net/fixture"
	q := v1.ProgressRequest{
		ID:               "request",
		WaitSeconds:      45,
		Speaker:          "Mira",
		Question:         file,
		Context:          []v1.ProgressLine{{Speaker: "Lolo", Text: "advent of code"}},
		ActiveTool:       &v1.ProgressTool{Name: toolspec.Search.Name},
		ReplyPreferences: map[string]string{"language": "English"},
		ChannelRules:     map[string]string{"topics": "Leave elections out."},
	}
	raw := progressInput(q)
	if raw != nil {
		t.Fatal("no public detail for the active search", string(raw))
	}
	q.Question = "Which release " + file
	raw = progressInput(q)
	var fields struct {
		Wait     int               `json:"wait_seconds"`
		Tool     observedTool      `json:"observed_tool"`
		Question string            `json:"public_question"`
		Rules    map[string]string `json:"channel_rules"`
	}
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if fields.Wait != 45 || fields.Tool.Name != toolspec.Search.Name || fields.Tool.Description != toolspec.Search.Description || fields.Question != "Which release" || fields.Rules["topics"] != "Leave elections out." {
		t.Fatal(fields)
	}
	for _, text := range []string{file, "Mira", "advent of code", "request"} {
		if strings.Contains(string(raw), text) {
			t.Fatal(string(raw))
		}
	}
}

func TestProgressSkipsEarlyLegacyRequests(t *testing.T) {
	g := Generator{}
	for _, seconds := range []int{0, 30, 44} {
		reply := g.Progress(t.Context(), v1.ProgressRequest{ID: "older-gateway", Queued: true, WaitSeconds: seconds})
		if reply.ID != "older-gateway" || reply.Text != "" || reply.Failure != "" || reply.Usage.Rounds != 0 {
			t.Fatal(reply)
		}
	}
}

func TestProgressFactsUseDefinitionsAndOperations(t *testing.T) {
	for _, definition := range toolspec.All {
		active := v1.ProgressTool{Name: definition.Name}
		if got := describeRunningTool(active); got == nil || got.ProgressTool != active || got.Description != definition.Description {
			t.Fatalf("%s: %+v", definition.Name, got)
		}
		for _, op := range definition.Operations {
			active.Operation = op.Name
			if got := describeRunningTool(active); got == nil || got.ProgressTool != active || got.Description != op.Description {
				t.Fatalf("%s.%s: %+v", definition.Name, op.Name, got)
			}
		}
	}
	q := v1.ProgressRequest{Question: "Read this chart", Running: []string{toolspec.Attachment.Name}}
	if body := string(progressInput(q)); !strings.Contains(body, `"name":"read_attachment"`) {
		t.Fatal(body)
	}
	q.Queued = true
	q.Question = ""
	if body := string(progressInput(q)); body != `{"queued":true}` {
		t.Fatal(body)
	}
	if body := progressInput(v1.ProgressRequest{Question: "What do you think?"}); body != nil {
		t.Fatal(string(body))
	}
}
