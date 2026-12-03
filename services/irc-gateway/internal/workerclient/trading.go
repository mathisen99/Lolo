package workerclient

import (
	"context"
	"errors"
	v1 "lolo.local/contracts/v1"
)

func (c *Client) PublishTradingBoard(ctx context.Context, snap v1.TradingSnapshot) (string, error) {
	var result v1.Link
	if err := c.Post(ctx, v1.TradingBoardPath, snap, &result); err != nil {
		return "", err
	}
	if !v1.ValidTradingBoardURL(result.URL) {
		return "", errors.New("invalid scoreboard URL")
	}
	return result.URL, nil
}
