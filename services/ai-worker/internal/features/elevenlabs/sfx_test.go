package elevenlabs

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSoundEffectUsesBoundedV3Request(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		if r.Method != "POST" || r.Header.Get("xi-api-key") != "fixture" || json.NewDecoder(r.Body).Decode(&in) != nil ||
			in["model_id"] != "eleven_text_to_sound_v3" || in["text"] != "soft chime" || in["duration_seconds"] != 0.6 {
			t.Error("invalid ElevenLabs request")
		}
		w.Header().Set("character-cost", "24")
		_, _ = w.Write([]byte("ID3fixture"))
	}))
	defer server.Close()
	client := New("fixture")
	client.endpoint = server.URL
	data, cost, err := client.Effect(t.Context(), "soft chime", .6)
	if err != nil || string(data) != "ID3fixture" || cost != 24 {
		t.Fatal(err, cost)
	}
}
