package botbin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"lolo.local/ai-worker/internal/meter"
	"lolo.local/ai-worker/internal/release"
	v1 "lolo.local/contracts/v1"
)

const MaxScrimshawScore = 16 << 10

type ScrimshawClient struct {
	token, key, endpoint string
	http                 *http.Client
}

type ScrimshawReceipt struct {
	URL       string    `json:"viewer_url"`
	ExpiresAt time.Time `json:"expires_at"`
}

type ScoreDiagnostic struct {
	Line    int    `json:"line"`
	Message string `json:"message"`
}

type InvalidScore struct {
	Errors []ScoreDiagnostic `json:"errors"`
}

func (*InvalidScore) Error() string { return "invalid_scrimshaw_score" }

func (c *PageClient) Scrimshaw() *ScrimshawClient {
	if c == nil || c.token == "" || len(c.key) != 64 {
		return nil
	}
	return &ScrimshawClient{token: c.token, key: c.key, endpoint: "https://botbin.net/api/lolo/scrimshaw", http: c.http}
}

func (c *ScrimshawClient) Publish(ctx context.Context, score string) (ScrimshawReceipt, error) {
	var receipt ScrimshawReceipt
	payload, err := json.Marshal(struct {
		Score string `json:"score"`
	}{score})
	if err != nil {
		return receipt, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return receipt, errors.New("scrimshaw_unavailable")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("X-Lolo-Publisher", c.key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", release.UserAgent)
	finish, err := meter.Begin(ctx, "botbin.scrimshaw")
	if err != nil {
		return receipt, err
	}
	event := v1.MeterEvent{Status: "unknown"}
	defer func() { finish(event) }()
	res, err := c.http.Do(req)
	if err != nil {
		return receipt, errors.New("scrimshaw_delivery_unconfirmed")
	}
	defer res.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(res.Body, 16<<10))
	switch res.StatusCode {
	case http.StatusCreated:
		event.Status, event.Units = "measured", int64(len(score))
		if decoder.Decode(&receipt) != nil || !v1.PageURL(receipt.URL) || receipt.ExpiresAt.IsZero() {
			return ScrimshawReceipt{}, errors.New("scrimshaw_delivery_unconfirmed")
		}
		return receipt, nil
	case http.StatusUnprocessableEntity:
		event.Status = "rejected"
		var invalid InvalidScore
		if decoder.Decode(&invalid) == nil && len(invalid.Errors) > 0 {
			return receipt, &invalid
		}
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound,
		http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType, http.StatusTooManyRequests:
		event.Status = "rejected"
		return receipt, errors.New("scrimshaw_publish_rejected")
	}
	return receipt, errors.New("scrimshaw_delivery_unconfirmed")
}
