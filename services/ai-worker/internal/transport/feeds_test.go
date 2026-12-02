package transport

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"lolo.local/ai-worker/internal/features/feeds"
	v1 "lolo.local/contracts/v1"
)

func TestFeedWorkerRoutesAndMeasuredClassifier(t *testing.T) {
	calls := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var params struct {
			Model string
			Max   int `json:"max_output_tokens"`
			Tools []any
		}
		if err := json.NewDecoder(r.Body).Decode(&params); err != nil || len(params.Tools) != 0 || params.Max != v1.FeedOutputLimit {
			t.Errorf("provider configuration %+v %v", params, err)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"model":"gpt-6-luna","status":"completed","usage":{"input_tokens":88,"output_tokens":11},"output":[{"type":"message","content":[{"type":"output_text","text":"{\"items\":[{\"match\":true,\"same\":1}]}"}]}]}`)
	}))
	defer provider.Close()
	mux := WithFeeds(http.NotFoundHandler(), feeds.NewClassifier(sdk.NewClient(option.WithAPIKey("test"), option.WithBaseURL(provider.URL))))
	request := func(path string, in, out any) {
		t.Helper()
		b, _ := json.Marshal(in)
		r := httptest.NewRequest("POST", path, bytes.NewReader(b))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), out) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	var snap v1.FeedSnapshot
	request(v1.FeedFetchPath, v1.FeedFetch{Source: "file:///unavailable", Limit: 10}, &snap)
	if snap.Failure == "" || calls != 0 {
		t.Fatal(snap, calls)
	}
	var answer v1.FeedVerdict
	b := v1.FeedBatch{Topic: "space", Candidates: []v1.FeedCandidate{{Title: "Rocket launch", Nearby: []string{"Rocket lifts off"}}}}
	request(v1.FeedClassifyPath, b, &answer)
	if calls != 1 || len(answer.Decisions) != 1 || !answer.Decisions[0].Match || answer.Decisions[0].Same != 1 || answer.Usage.Input != 88 || answer.Usage.Output != 11 {
		t.Fatal(answer, calls)
	}
	b.Candidates[0].Nearby = nil
	answer = v1.FeedVerdict{}
	request(v1.FeedClassifyPath, b, &answer)
	if len(answer.Decisions) != 0 || answer.Usage.Input != 88 {
		t.Fatal("invalid verdict should preserve usage", answer)
	}
}

func TestFreeAccountEndpointRejectsOtherFeedsAndRankClassification(t *testing.T) {
	h := WithFeeds(http.NotFoundHandler(), nil)
	for _, q := range []v1.FeedFetch{{Source: v1.HackerNewsTop, Limit: 1}, {Source: "x:example", Limit: 1, VerifyRankFor: "ask", Metered: true}} {
		b, _ := json.Marshal(q)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", v1.FreeSocialFetchPath, bytes.NewReader(b)))
		if w.Code != http.StatusBadRequest {
			t.Fatal(w.Code)
		}
	}
}
