package transport

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	v1 "lolo.local/contracts/v1"
)

type GameRunner interface {
	Ready() bool
	Run(context.Context, v1.GameJob, func(v1.GameUpdate) error) v1.GameUpdate
	Receipt(context.Context, string) (v1.GameUpdate, error)
}

func WithGames(chat http.Handler, games GameRunner) http.Handler {
	if games == nil || !games.Ready() {
		return chat
	}
	mux := http.NewServeMux()
	mux.Handle("/", chat)
	mux.HandleFunc("POST "+v1.GameRequestPath, func(w http.ResponseWriter, r *http.Request) {
		job, ok := decodeGameJob(w, r)
		if !ok || strings.TrimSpace(job.Brief) == "" || len(job.Brief) > 2048 || !v1.ValidGameImages(job.Images) {
			http.Error(w, "invalid game request", 400)
			return
		}
		job.IncludeActivity = r.URL.Query().Get(v1.GameActivityQuery) == "1"
		controller := http.NewResponseController(w)
		if err := controller.SetWriteDeadline(time.Time{}); err != nil {
			http.Error(w, "game streaming unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		stream := json.NewEncoder(w)
		stream.SetEscapeHTML(false)
		report := func(update v1.GameUpdate) error {
			// Limit a blocked socket write without putting a deadline on the next Codex turn.
			if err := controller.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
				return err
			}
			if err := stream.Encode(update); err != nil {
				return err
			}
			if err := controller.Flush(); err != nil {
				return err
			}
			return controller.SetWriteDeadline(time.Time{})
		}
		_ = report(games.Run(r.Context(), job, report))
	})
	mux.HandleFunc("POST "+v1.GameReceiptPath, func(w http.ResponseWriter, r *http.Request) {
		job, ok := decodeGameJob(w, r)
		if !ok {
			http.Error(w, "invalid game ID", 400)
			return
		}
		receipt, err := games.Receipt(r.Context(), job.ID)
		if err != nil {
			http.Error(w, "game receipt unavailable", 502)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(receipt)
	})
	return mux
}

func decodeGameJob(w http.ResponseWriter, r *http.Request) (job v1.GameJob, ok bool) {
	limit := int64(4 << 10)
	if r.URL.Path == v1.GameRequestPath {
		limit = v1.GamePayloadLimit
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	ok = decoder.Decode(&job) == nil && decoder.Decode(&struct{}{}) == io.EOF && v1.GameID(job.ID)
	return
}
