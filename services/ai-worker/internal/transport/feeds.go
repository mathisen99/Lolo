package transport

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"lolo.local/ai-worker/internal/features/feeds"
	"lolo.local/ai-worker/internal/meter"
	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
)

func WithFeeds(chat http.Handler, classifier *feeds.Classifier) http.Handler {
	mux := http.NewServeMux()
	ledger := unixhttp.New(v1.ToolSocket())
	mux.Handle("/", chat)
	fetch := func(w http.ResponseWriter, r *http.Request) {
		var q v1.FeedFetch
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, v1.FeedPayloadLimit)).Decode(&q) != nil {
			http.Error(w, "invalid feed", 400)
			return
		}
		_, social := v1.ParseSocialSource(q.Source)
		if r.URL.Path == v1.FreeSocialFetchPath && !social || social && q.VerifyRankFor != "" {
			http.Error(w, "invalid account feed", http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		snap := feeds.Fetch(ctx, q)
		if q.VerifyRankFor != "" && snap.Failure == "" && !snap.Ranked {
			work := meter.Bind(ctx, q.VerifyRankFor, q.Metered, ledger)
			snap.Ranked = classifier.VerifyRank(work, snap)
		}
		json.NewEncoder(w).Encode(snap)
	}
	mux.HandleFunc("POST "+v1.FeedFetchPath, fetch)
	mux.HandleFunc("POST "+v1.FreeSocialFetchPath, fetch)
	mux.HandleFunc("POST "+v1.FeedClassifyPath, func(w http.ResponseWriter, r *http.Request) {
		var b v1.FeedBatch
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&b) != nil {
			http.Error(w, "invalid batch", 400)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		json.NewEncoder(w).Encode(classifier.Classify(ctx, b))
	})
	return mux
}
