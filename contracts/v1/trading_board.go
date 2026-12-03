package v1

import (
	"regexp"
	"time"
)

// TradingSnapshot is the public game projection. IRC identities and order
// records stay in the gateway; this is also the entire Botbin write payload.
type TradingSnapshot struct {
	Network string          `json:"network"`
	AsOf    time.Time       `json:"as_of"`
	Leagues []TradingLeague `json:"leagues"`
}
type TradingLeague struct {
	Channel  string        `json:"channel"`
	Week     time.Time     `json:"week"`
	Weekly   []TradingRank `json:"weekly"`
	Wealth   []TradingRank `json:"wealth"`
	Previous []TradingRank `json:"previous"`
	Active   []PublicTrade `json:"active"`
	Recent   []PublicTrade `json:"recent"`
	Best     *PublicTrade  `json:"best"`
	Worst    *PublicTrade  `json:"worst"`
	Wins     int           `json:"wins"`
	Losses   int           `json:"losses"`
	Flat     int           `json:"flat"`
}
type TradingRank struct {
	Rank   int    `json:"rank"`
	Nick   string `json:"nick"`
	Equity int64  `json:"equity_cents"`
	Gain   int64  `json:"gain_cents"`
}
type PublicTrade struct {
	ID       int64     `json:"id"`
	Nick     string    `json:"nick"`
	Asset    string    `json:"asset"`
	Side     string    `json:"side"`
	Kind     string    `json:"kind"`
	Status   string    `json:"status"`
	Stake    int64     `json:"stake_cents"`
	PnL      int64     `json:"pnl_cents"`
	Leverage int64     `json:"leverage"`
	Accepted time.Time `json:"accepted"`
	Opened   time.Time `json:"opened,omitzero"`
	Expires  time.Time `json:"expires,omitzero"`
	Closed   time.Time `json:"closed,omitzero"`
}

const TradingBoardPath = "/v1/trading-board"
const TradingBoardLimit = 8 << 20

var tradingBoardURL = regexp.MustCompile(`^https://botbin\.net/trading/[a-f0-9]{24}$`)

func ValidTradingBoardURL(s string) bool { return tradingBoardURL.MatchString(s) }
