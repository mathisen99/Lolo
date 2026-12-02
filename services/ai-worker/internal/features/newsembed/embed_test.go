package newsembed

import (
	"encoding/json"
	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	v1 "lolo.local/contracts/v1"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEmbeddingProviderValidatesSpaceIndicesAndMeasuredUsage(t *testing.T) {
	for _, tc := range []string{"valid", "model", "size", "duplicate", "usage"} {
		t.Run(tc, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var p struct {
					Input      []string
					Model      string
					Dimensions int
				}
				if e := json.NewDecoder(r.Body).Decode(&p); e != nil || r.URL.Path != "/embeddings" || p.Model != v1.NewsModel || p.Dimensions != 512 || len(p.Input) != 2 {
					t.Error(p, e)
				}
				n := 512
				if tc == "size" {
					n--
				}
				v := make([]float64, n)
				v[0] = 2
				v2 := make([]float64, n)
				v2[1] = 1
				index := 0
				if tc == "duplicate" {
					index = 1
				}
				tokens := 5
				if tc == "usage" {
					tokens = 0
				}
				model := v1.NewsModel
				if tc == "model" {
					model = "different"
				}
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]any{"model": model, "usage": map[string]int{"prompt_tokens": tokens, "total_tokens": tokens}, "data": []any{map[string]any{"index": 1, "embedding": v2}, map[string]any{"index": index, "embedding": v}}})
			}))
			defer server.Close()
			c := Client{sdk.NewClient(option.WithAPIKey("fixture"), option.WithBaseURL(server.URL+"/"), option.WithMaxRetries(0))}
			got := c.Embed(t.Context(), v1.NewsEmbedRequest{Space: v1.NewsSpace, Texts: []string{"one", "two"}})
			if tc == "valid" {
				if got.Status != "ok" || got.Input != 5 || len(got.Vectors) != 2 {
					t.Fatal(got.Status, got.Input)
				}
				v := make([]float64, 512)
				v[0] = 1
				if sim, ok := v1.NewsSimilarity(got.Vectors[0], v1.PackNewsVector(v)); !ok || sim != 1 {
					t.Fatal(sim, ok)
				}
			} else if got.Status == "ok" || len(got.Vectors) != 0 {
				t.Fatal(tc)
			}
		})
	}
}
