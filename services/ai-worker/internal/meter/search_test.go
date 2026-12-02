package meter

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/responses"
	"lolo.local/contracts/modelpolicy"
)

func TestSearchReservationSettlement(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		left   int
	}{
		{"one action", 200, `{"status":"completed","output":[{"type":"web_search_call","action":{"type":"search"}},{"type":"message"}],"tool_usage":{"web_search":{"num_requests":7}}}`, 5},
		{"two actions", 200, `{"status":"completed","output":[{"type":"web_search_call","action":{"type":"open_page"}},{"type":"web_search_call","action":{"type":"find_in_page"}}]}`, 4},
		{"unknown output", 200, `{"status":"completed"}`, 3},
		{"incomplete response", 200, `{"status":"incomplete","output":[{"type":"web_search_call"}]}`, 3},
		{"provider rejection", 429, `{"error":{"message":"rate limited"}}`, 5},
		{"uncertain submission", 503, `{"error":{"message":"service unavailable"}}`, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var p struct {
					Max int `json:"max_tool_calls"`
				}
				if err := json.NewDecoder(r.Body).Decode(&p); err != nil || p.Max != 3 {
					t.Errorf("cap=%d err=%v", p.Max, err)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			client := sdk.NewClient(option.WithAPIKey("test"), option.WithBaseURL(srv.URL+"/"), option.WithMaxRetries(0))
			b := NewBudget(8192, 6, 3)
			b.Tool()
			ctx, release := ReserveSearch(ForAgent(context.Background(), "main", modelpolicy.Default(), b), b)
			_, err := Response(ctx, client, "openai.web_search", responses.ResponseNewParams{Model: modelpolicy.Sol, MaxOutputTokens: sdk.Int(512)})
			if (err != nil) != (tc.status != 200) {
				t.Fatalf("provider status %d, err=%v", tc.status, err)
			}
			release()
			release()
			if _, left, _ := b.Available(); left != tc.left {
				t.Errorf("have %d tool slots, want %d", left, tc.left)
			}
		})
	}
}

func TestSearchReservationsAcrossBatchAndChild(t *testing.T) {
	b := NewBudget(8192, 12, 6)
	for range 3 {
		b.Tool()
	} // Two searches and a child launch.
	child := b.Branches(1)[0]
	child.Tool()
	a, releaseA := ReserveSearch(context.Background(), b)
	z, releaseZ := ReserveSearch(context.Background(), b)
	k, releaseK := ReserveSearch(context.Background(), child)
	extra := func(ctx context.Context) int { return ctx.Value(searchAllowanceKey{}).(*searchAllowance).extra }
	if extra(a) != 2 || extra(z) != 1 || extra(k) != 2 {
		t.Fatalf("allocations %d %d %d", extra(a), extra(z), extra(k))
	}
	// All three calls can be cancelled before submission.
	releaseA()
	releaseZ()
	releaseK()
	b.Reclaim(child)
	if _, left, _ := b.Available(); left != 8 {
		t.Errorf("remaining tools=%d", left)
	}
}

func TestCancelledSearchSettlesOnlyKnownWork(t *testing.T) {
	for _, afterSend := range []bool{false, true} {
		sent := make(chan struct{})
		complete := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(sent)
			<-complete
		}))
		client := sdk.NewClient(option.WithAPIKey("test"), option.WithBaseURL(srv.URL+"/"), option.WithMaxRetries(0))
		b := NewBudget(8192, 5, 3)
		b.Tool()
		parent, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		ctx, release := ReserveSearch(ForAgent(parent, "main", modelpolicy.Default(), b), b)
		if !afterSend {
			cancel()
		}
		done := make(chan error, 1)
		go func() {
			_, err := Response(ctx, client, "openai.web_search", responses.ResponseNewParams{Model: modelpolicy.Sol, MaxOutputTokens: sdk.Int(512)})
			done <- err
		}()
		want := 4
		if afterSend {
			<-sent
			cancel()
			want = 2
		}
		err := <-done
		close(complete)
		srv.Close()
		release()
		if _, left, _ := b.Available(); err == nil || left != want {
			t.Fatalf("after submission=%v: slots=%d want=%d error=%v", afterSend, left, want, err)
		}
	}
}
