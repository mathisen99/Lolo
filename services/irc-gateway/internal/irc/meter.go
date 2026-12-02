package irc

import (
	"encoding/json"
	"errors"
	"lolo.local/irc-gateway/internal/state"
	"net/http"

	v1 "lolo.local/contracts/v1"
)

func (g *Gateway) meter(w http.ResponseWriter, r *http.Request) {
	var e v1.MeterEvent
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&e) != nil {
		http.Error(w, "invalid event", 400)
		return
	}
	if err := g.DB.Meter(e); err != nil {
		if errors.Is(err, state.ErrDenied) {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(false)
			return
		}
		http.Error(w, "usage entry unavailable", 409)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(true)
}
