package modelrouting

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"lolo.local/ai-worker/internal/features/channelreply"
	"lolo.local/contracts/modelpolicy"
	v1 "lolo.local/contracts/v1"
)

func TestParticipationRoutesAndEvidence(t *testing.T) {
	choices := map[string]any{"main": modelpolicy.Profile{Model: modelpolicy.Sol, Effort: "medium"}, "selection_evidence": "use Sol medium"}
	cases := []struct {
		name, ask string
		responder *string
		target    string
		choices   any
		silent    bool
		model     string
	}{
		{"default reply", "Lolo go ahead", new("Lolo"), "", nil, false, ""},
		{"contextual recipient", "Lolo ^", new("LOLO"), "Kai", nil, false, ""},
		{"target and model", "Lolo tell Kai and use Sol medium", new("Lolo"), "Kai", choices, false, modelpolicy.Sol},
		{"stale model choice discarded", "Lolo go ahead", new("Lolo"), "", choices, false, ""},
		{"another member invited", "Kai: what do you think of Lolo?", new("Kai"), "", nil, true, ""},
		{"peer prefix then direct question", "Kai: Lolo what do you think of this design?", new("Lolo"), "", nil, false, ""},
		{"tagged reply then direct question", "Lolo what do you think of the design Kai posted?", new("Lolo"), "", nil, false, ""},
		{"nobody invited", "Lolo please stay quiet", new(""), "", nil, true, ""},
		{"missing decision", "Lolo go ahead", nil, "", nil, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ask := v1.Line{Speaker: "Mira", Person: "p", Text: tc.ask}
			if strings.HasPrefix(tc.ask, "Kai:") {
				ask.AddressedTo = "Kai"
			}
			if tc.name == "tagged reply then direct question" {
				ask.AddressedTo, ask.ReplyTo = "Kai", "earlier"
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var p struct {
					Input []struct{ Content string }
					Text  struct {
						Format struct {
							Type   string
							Schema struct{ Required []string }
						}
					}
				}
				if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
					t.Error(err)
					return
				}
				if p.Text.Format.Type != "json_schema" || !slices.Contains(p.Text.Format.Schema.Required, "invited_responder") || len(p.Input) != 2 {
					t.Errorf("unexpected routing input: %+v", p)
					return
				}
				var transcript struct {
					Lines []channelreply.DialogueLine `json:"preceding_channel_lines_oldest_first"`
				}
				if err := json.Unmarshal([]byte(p.Input[0].Content), &transcript); err != nil {
					t.Error(err)
					return
				}
				earlier := channelreply.DialogueLine{Source: "channel", Speaker: "Kai", Text: "earlier question"}
				if len(transcript.Lines) != 1 || transcript.Lines[0] != earlier {
					t.Errorf("unexpected IRC transcript: %+v", transcript)
				}
				var current struct {
					Speaker string
					Text    string `json:"current_mention"`
					Bot     string `json:"your_nick"`
					Parent  string `json:"irc_reply_parent_speaker"`
					Leading string `json:"leading_channel_nick"`
				}
				if err := json.Unmarshal([]byte(p.Input[1].Content), &current); err != nil {
					t.Error(err)
					return
				}
				expectedLeading, expectedParent := ask.AddressedTo, ""
				expectedText := ask.Text
				if ask.ReplyTo != "" {
					expectedLeading, expectedParent = "", ask.AddressedTo
				} else if ask.AddressedTo != "" {
					expectedText = strings.TrimPrefix(ask.Text, "Kai: ")
				}
				if current.Speaker != ask.Speaker || current.Text != expectedText || current.Bot != "Lolo" || current.Parent != expectedParent || current.Leading != expectedLeading || strings.Contains(p.Input[1].Content, `"irc_address_points_to_you"`) || strings.Contains(p.Input[1].Content, `"irc_addressee"`) {
					t.Errorf("unexpected current IRC mention: %+v", current)
				}
				args := map[string]any{"basis": "Fixture interpretation", "choices": tc.choices, "reply_to": tc.target}
				if tc.responder != nil {
					args["invited_responder"] = *tc.responder
				}
				raw, _ := json.Marshal(args)
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": string(raw)}}}}})
			}))
			defer server.Close()
			client := sdk.NewClient(option.WithBaseURL(server.URL+"/"), option.WithAPIKey("fixture"))
			route, _, err := Select(context.Background(), client, v1.Request{Bot: "Lolo", Participation: true, Ask: ask, History: []v1.Line{{Speaker: "Kai", Person: "other", Text: "earlier question"}}})
			if tc.responder == nil {
				if err == nil {
					t.Fatal("accepted a response without a participation decision")
				}
				return
			}
			if err != nil || route.Silent != tc.silent || route.ReplyTo != tc.target || route.Main.Model != tc.model {
				t.Fatal(route, err)
			}
		})
	}
}

func TestOlderGatewayRequiresOnlyExecutionAndAudience(t *testing.T) {
	schema := routingSchema(false)
	if !slices.Equal(schema["required"].([]string), []string{"reply_to", "choices"}) {
		t.Fatal(schema["required"])
	}
}

func TestRoutingRetriesExhaustedReasoningWithoutExecutingPartialLookup(t *testing.T) {
	var attempts int
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Max   int `json:"max_output_tokens"`
			Input json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		attempts++
		w.Header().Set("Content-Type", "application/json")
		if attempts == 1 {
			if req.Max != 1024 {
				t.Error(req.Max)
			}
			w.Write([]byte(`{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"function_call","name":"history_search","call_id":"partial","arguments":"{"}],"usage":{"output_tokens":1024,"output_tokens_details":{"reasoning_tokens":1024}}}`))
			return
		}
		if attempts != 2 || req.Max <= 1024 || strings.Contains(string(req.Input), "partial") {
			t.Error("invalid retry", attempts, req.Max)
		}
		w.Write([]byte(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"invited_responder\":\"\",\"choices\":null}"}]}],"usage":{"output_tokens":30}}`))
	}))
	defer api.Close()
	client := sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(api.URL+"/"))
	route, u, err := Select(t.Context(), client, v1.Request{Bot: "Lolo", ChannelContext: true, Participation: true, Ask: v1.Line{Speaker: "Mira", Text: "I meant Lolo runs here."}})
	if err != nil || !route.Silent || attempts != 2 || u.Output != 1054 || u.Rounds != 2 || u.Reasoning != 1024 {
		t.Fatal(route, u, err)
	}
}

func TestDeliveryToPrefixRequiresGroundedDirection(t *testing.T) {
	for _, tc := range []struct{ body, evidence, want string }{
		{"Kai: Lolo what do you think of the design?", "Kai:", "Mira"},
		{"Kai: Lolo what do you think of the design?", "tell Kai", "Mira"},
		{"Kai: Lolo, please explain the design to Kai.", "explain the design to Kai", "Kai"},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			value, _ := json.Marshal(map[string]any{"invited_responder": "Lolo", "choices": nil, "recipient": map[string]string{"kind": "named_recipient", "nick": "Kai", "delivery_evidence": tc.evidence}})
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": string(value)}}}}})
		}))
		client := sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(server.URL+"/"))
		route, _, err := Select(t.Context(), client, v1.Request{Bot: "Lolo", ChannelContext: true, Participation: true, Ask: v1.Line{Speaker: "Mira", AddressedTo: "Kai", Text: tc.body}})
		server.Close()
		if err != nil || route.Silent || route.ReplyTo != tc.want {
			t.Fatal(tc, route, err)
		}
	}
}

func TestRoutingTransientFailureBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name       string
		code, want int
		delay      string
	}{
		{"persistent outage", 503, 2, ""},
		{"bad request", 400, 1, ""},
		{"rate limit", 429, 1, ""},
		{"provider backoff", 503, 1, "60"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Retry-After", tc.delay)
				w.WriteHeader(tc.code)
				w.Write([]byte(`{"error":{"message":"fixture"}}`))
			}))
			defer api.Close()
			client := sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(api.URL+"/"), option.WithMaxRetries(0))
			route, usage, err := Select(t.Context(), client, v1.Request{Bot: "Lolo", Participation: true})
			if err == nil || route.Silent || int(calls.Load()) != tc.want || int(usage.Rounds) != tc.want {
				t.Fatal(err, route, usage, calls.Load())
			}
		})
	}
}
