package botbin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"

	"lolo.local/ai-worker/internal/release"
	v1 "lolo.local/contracts/v1"
)

type GameBundle struct {
	Images     [][]byte          `json:"images,omitempty"`
	Title      string            `json:"title"`
	Body       string            `json:"body"`
	Style      string            `json:"style"`
	Script     string            `json:"script"`
	Score      string            `json:"score"`
	Effects    map[string][]byte `json:"effects,omitempty"`
	Soundtrack []byte            `json:"soundtrack,omitempty"`
}

type GamePreview struct {
	HTML   string
	Policy string
}

type GameReceipt struct {
	ID        string    `json:"job_id"`
	URL       string    `json:"viewer_url"`
	ExpiresAt time.Time `json:"expires_at"`
}

type InvalidGame string

func (e InvalidGame) Error() string { return string(e) }

type GameClient struct {
	token, key, endpoint string
	http                 *http.Client
}

func (c *PageClient) Games() *GameClient {
	if c == nil || c.token == "" || len(c.key) != 64 {
		return nil
	}
	return &GameClient{c.token, c.key, "https://botbin.net/api/lolo/games", c.http}
}

func (c *GameClient) Preview(ctx context.Context, b GameBundle) (GamePreview, error) {
	resp, err := c.request(ctx, "POST", "/preview", "", &b)
	if err != nil {
		return GamePreview{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return GamePreview{}, gameHTTPError(resp)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (9<<20)+1))
	policy := resp.Header.Get("Content-Security-Policy")
	if err != nil || len(data) > 9<<20 || !strings.Contains(policy, "sandbox allow-scripts;") {
		return GamePreview{}, errors.New("invalid game preview")
	}
	return GamePreview{string(data), policy}, nil
}

func (c *GameClient) Publish(ctx context.Context, id string, b GameBundle) (GameReceipt, error) {
	resp, err := c.request(ctx, "POST", "", id, &b)
	if err != nil {
		return GameReceipt{}, err
	}
	defer resp.Body.Close()
	return readGameReceipt(resp, id)
}

func (c *GameClient) Receipt(ctx context.Context, id string) (GameReceipt, error) {
	resp, err := c.request(ctx, "GET", "/"+id, id, nil)
	if err != nil {
		return GameReceipt{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return GameReceipt{}, nil
	}
	return readGameReceipt(resp, id)
}

func (c *GameClient) request(ctx context.Context, method, path, id string, b *GameBundle) (*http.Response, error) {
	var body io.Reader
	if b != nil {
		payload, err := json.Marshal(b)
		if err != nil {
			return nil, err
		}
		if len(payload) > 8<<20 {
			return nil, InvalidGame("Game bundle exceeds 8 MiB.")
		}
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("X-Lolo-Publisher", c.key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", release.UserAgent)
	if id != "" {
		req.Header.Set("X-Lolo-Game", id)
	}
	return c.http.Do(req)
}

func readGameReceipt(resp *http.Response, id string) (GameReceipt, error) {
	if resp.StatusCode != 200 && resp.StatusCode != 201 {
		return GameReceipt{}, gameHTTPError(resp)
	}
	var out GameReceipt
	if json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&out) != nil || out.ID != id || !v1.PageURL(out.URL) || !out.ExpiresAt.After(time.Now()) {
		return GameReceipt{}, errors.New("invalid game receipt")
	}
	return out, nil
}

func gameHTTPError(resp *http.Response) error {
	if resp.StatusCode == 400 || resp.StatusCode == 413 || resp.StatusCode == 422 {
		var body struct{ Message string }
		if json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&body) == nil {
			clean := strings.Map(func(r rune) rune {
				if unicode.IsControl(r) {
					return ' '
				}
				return r
			}, body.Message)
			if clean != "" && len(clean) <= 400 {
				return InvalidGame(clean)
			}
		}
		return InvalidGame("Botbin rejected the game source.")
	}
	return errors.New("Botbin game service returned " + resp.Status)
}
