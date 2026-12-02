package transport

import (
	"context"
	"encoding/json"
	"lolo.local/ai-worker/internal/meter"
	"lolo.local/contracts/unixhttp"

	v1 "lolo.local/contracts/v1"

	"net/http"

	"time"
)

type Generator interface {
	Generate(context.Context, v1.Request) v1.Reply
	Progress(context.Context, v1.ProgressRequest) v1.ProgressReply
}
type Uploader interface {
	Publish(context.Context, string, string) (string, error)
}

func Handler(g Generator, b Uploader) http.Handler {
	mux := http.NewServeMux()
	ledger := unixhttp.New(v1.ToolSocket())
	slots := make(chan struct{}, 2)
	generate := func(w http.ResponseWriter, r *http.Request) {
		var q v1.Request
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&q) != nil || q.ID == "" || q.Ask.Text == "" || q.Channel == "" {
			http.Error(w, "invalid request", 400)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "busy", 429)
			return
		}
		deadline := time.Now().Add(v1.RequestTimeout)
		if q.OwnerBudget && q.ModelDefault != nil {
			deadline = time.Now().Add(v1.OwnerRequestTimeout)
		}
		if q.Deadline > 0 && time.UnixMilli(q.Deadline).Before(deadline) {
			deadline = time.UnixMilli(q.Deadline)
		}
		ctx, cancel := context.WithDeadline(r.Context(), deadline)
		defer cancel()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(g.Generate(meter.Bind(ctx, q.ID, q.Metered, ledger), q))
	}
	mux.HandleFunc("POST /v1/requests", generate)
	mux.HandleFunc("POST /v1/model-requests", generate)
	progressSlots := make(chan struct{}, 2)
	mux.HandleFunc("POST /v1/progress", func(w http.ResponseWriter, r *http.Request) {
		var q v1.ProgressRequest
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&q) != nil || q.ID == "" || q.Question == "" {
			http.Error(w, "invalid progress request", 400)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		select {
		case progressSlots <- struct{}{}:
			defer func() { <-progressSlots }()
		case <-ctx.Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if ctx.Err() != nil {
			return
		}
		work := ctx
		if q.Metered {
			// An already submitted progress call can outlive IRC delivery. Collect its receipt within the original limit.
			deadline, _ := ctx.Deadline()
			var stop context.CancelFunc
			work, stop = context.WithDeadline(context.WithoutCancel(ctx), deadline)
			defer stop()
		}
		json.NewEncoder(w).Encode(g.Progress(meter.Bind(work, q.ID, q.Metered, ledger), q))
	})
	mux.HandleFunc("POST /v1/pastes", func(w http.ResponseWriter, r *http.Request) {
		var q v1.Paste
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)).Decode(&q) != nil || q.ID == "" || q.Answer == "" {
			http.Error(w, "invalid paste", 400)
			return
		}
		link, err := b.Publish(meter.Bind(r.Context(), q.ID, q.Metered, ledger), q.ID, q.Answer)
		if err != nil {
			http.Error(w, "paste unavailable", 502)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v1.Link{ID: q.ID, URL: link})
	})
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	return mux
}
