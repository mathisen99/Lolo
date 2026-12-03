package botbin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	v1 "lolo.local/contracts/v1"
)

func (c *PageClient) PublishTradingBoard(ctx context.Context, snap v1.TradingSnapshot) (string, error) {
	if c == nil || c.token == "" || len(c.key) != 64 {
		return "", errors.New("scoreboard publisher unavailable")
	}
	body, err := json.Marshal(snap)
	if err != nil || len(body) > v1.TradingBoardLimit {
		return "", errors.New("invalid scoreboard")
	}
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimSuffix(c.endpoint, "/pages")+"/trading", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("X-Lolo-Publisher", c.key)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", errors.New("scoreboard upload unavailable")
	}
	defer resp.Body.Close()
	var receipt struct {
		URL string `json:"url"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 2048)).Decode(&receipt) != nil || !v1.ValidTradingBoardURL(receipt.URL) {
		return "", errors.New("scoreboard upload not confirmed")
	}
	return receipt.URL, nil
}
