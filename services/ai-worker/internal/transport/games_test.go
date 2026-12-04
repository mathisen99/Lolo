package transport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	v1 "lolo.local/contracts/v1"
)

type waitingGame struct{ resumed chan struct{} }

func (g waitingGame) Ready() bool { return true }

func (g waitingGame) Run(ctx context.Context, job v1.GameJob, report func(v1.GameUpdate) error) v1.GameUpdate {
	if _, deadline := ctx.Deadline(); deadline {
		return v1.GameUpdate{ID: job.ID, Stage: "failed"}
	}
	if err := report(v1.GameUpdate{ID: job.ID, Stage: "building"}); err != nil {
		return v1.GameUpdate{ID: job.ID, Stage: "failed"}
	}
	select {
	case <-ctx.Done():
		return v1.GameUpdate{ID: job.ID, Stage: "failed"}
	case <-g.resumed:
		return v1.GameUpdate{ID: job.ID, Stage: "testing"}
	}
}

func (g waitingGame) Receipt(context.Context, string) (v1.GameUpdate, error) {
	return v1.GameUpdate{}, nil
}

func TestGameCanReportAfterServerWriteTimeout(t *testing.T) {
	resume := make(chan struct{})
	srv := httptest.NewUnstartedServer(WithGames(http.NotFoundHandler(), waitingGame{resume}))
	srv.Config.WriteTimeout = 30 * time.Millisecond
	srv.Start()
	defer srv.Close()
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	body := strings.NewReader(`{"id":"ABCDEFGHIJKLMNOPQRST","brief":"arcade"}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+v1.GameRequestPath, body)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	decoder := json.NewDecoder(resp.Body)
	var update v1.GameUpdate
	if err := decoder.Decode(&update); err != nil || update.Stage != "building" {
		t.Fatalf("first stage: %+v, %v", update, err)
	}
	time.Sleep(3 * srv.Config.WriteTimeout)
	close(resume)
	if err := decoder.Decode(&update); err != nil || update.Stage != "testing" {
		t.Fatalf("stage after idle authoring: %+v, %v", update, err)
	}
}
