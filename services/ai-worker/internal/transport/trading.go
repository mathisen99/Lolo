package transport

import (
	"context"
	"encoding/json"
	"io"
	v1 "lolo.local/contracts/v1"
	"net/http"
)

type boardPublisher interface {
	PublishTradingBoard(context.Context, v1.TradingSnapshot) (string, error)
}

func WithTradingBoard(next http.Handler, pub boardPublisher) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", next)
	mux.HandleFunc("POST "+v1.TradingBoardPath, func(w http.ResponseWriter, r *http.Request) {
		var snap v1.TradingSnapshot
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, v1.TradingBoardLimit))
		dec.DisallowUnknownFields()
		if dec.Decode(&snap) != nil || dec.Decode(&struct{}{}) != io.EOF || snap.AsOf.IsZero() || snap.Leagues == nil || (snap.Network != "Libera" && snap.Network != "Rizon") {
			http.Error(w, "invalid scoreboard", 400)
			return
		}
		url, err := pub.PublishTradingBoard(r.Context(), snap)
		if err != nil {
			http.Error(w, "scoreboard unavailable", 502)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v1.Link{URL: url})
	})
	return mux
}
