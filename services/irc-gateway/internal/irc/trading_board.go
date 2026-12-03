package irc

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"log/slog"
	"time"

	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

type tradingPublisher interface {
	PublishTradingBoard(context.Context, v1.TradingSnapshot) (string, error)
}

func (g *Gateway) runTradingBoard(ctx context.Context, pub tradingPublisher) {
	var previous [32]byte
	var last time.Time
	reader, err := state.Reader(g.DB.Dir)
	if err != nil {
		slog.Warn("Could not open scoreboard reader")
		return
	}
	defer reader.Close()
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		now := time.Now()
		work, stop := context.WithTimeout(ctx, 25*time.Second)
		snap, err := g.marketService().Snapshot(work, reader, g.Config.TradingNetwork, now)
		if err == nil {
			var data []byte
			data, err = json.Marshal(snap.Leagues)
			digest := sha256.Sum256(data)
			if err == nil && (digest != previous || now.Sub(last) >= 2*time.Minute) {
				var link string
				link, err = pub.PublishTradingBoard(work, snap)
				if err == nil && v1.ValidTradingBoardURL(link) {
					g.tradingURL.Store(link)
					previous = digest
					last = now
				}
			}
		}
		stop()
		if err != nil && ctx.Err() == nil {
			slog.Warn("Trading scoreboard update unavailable")
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
func (g *Gateway) tradingBoard(args map[string]string) v1.ToolResult {
	for k, v := range args {
		if k != "action" && v != "" {
			return v1.ToolResult{Status: "invalid_arguments"}
		}
	}
	link, _ := g.tradingURL.Load().(string)
	if link == "" {
		return v1.ToolResult{Status: "unavailable"}
	}
	return v1.ToolResult{Status: "ok", Count: 1, Data: map[string]string{"scoreboard_url": link, "rankings": "separate per network and channel"}, SourceURLs: []string{link}}
}
