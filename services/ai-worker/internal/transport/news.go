package transport

import (
	"context"
	"encoding/json"
	v1 "lolo.local/contracts/v1"
	"net/http"
	"time"
)

type newsEmbedder interface {
	Embed(context.Context, v1.NewsEmbedRequest) v1.NewsEmbeddings
}

func WithNews(next http.Handler, provider newsEmbedder) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", next)
	slots := make(chan struct{}, 2)
	mux.HandleFunc("POST "+v1.NewsEmbedPath, func(w http.ResponseWriter, r *http.Request) {
		var q v1.NewsEmbedRequest
		if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&q); e != nil || q.Reserve() == 0 {
			http.Error(w, "invalid embedding batch", 400)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			json.NewEncoder(w).Encode(v1.NewsEmbeddings{Space: v1.NewsSpace, Status: "not_submitted"})
			return
		}
		ctx, stop := context.WithTimeout(r.Context(), 8*time.Second)
		defer stop()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(provider.Embed(ctx, q))
	})
	return mux
}
