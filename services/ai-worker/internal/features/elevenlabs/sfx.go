// Package elevenlabs generates short sound effects using the ElevenLabs API.
package elevenlabs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"
)

const maxEffect = 128 << 10

type Client struct {
	apiKey   string
	endpoint string
	http     *http.Client
}

func New(key string) *Client {
	if key == "" {
		return nil
	}
	return &Client{
		apiKey: key, endpoint: "https://api.elevenlabs.io/v1/sound-generation?output_format=mp3_44100_128",
		http: &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

func (c *Client) Effect(ctx context.Context, prompt string, duration float64) ([]byte, int, error) {
	if c == nil {
		return nil, 0, errors.New("ElevenLabs unavailable")
	}
	body, err := json.Marshal(struct {
		Text     string  `json:"text"`
		Duration float64 `json:"duration_seconds"`
		Model    string  `json:"model_id"`
	}{prompt, duration, "eleven_text_to_sound_v3"})
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("xi-api-key", c.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "audio/mpeg")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, errors.New("ElevenLabs delivery unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, 0, errors.New("ElevenLabs returned " + resp.Status)
	}
	audio, err := io.ReadAll(io.LimitReader(resp.Body, maxEffect+1))
	cost, _ := strconv.Atoi(resp.Header.Get("character-cost"))
	if err != nil || len(audio) > maxEffect || len(audio) < 4 || !(string(audio[:3]) == "ID3" || audio[0] == 0xff && audio[1]&0xe0 == 0xe0) {
		return nil, cost, errors.New("invalid ElevenLabs MP3")
	}
	return audio, cost, nil
}
