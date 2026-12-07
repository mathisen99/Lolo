package trading

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"lolo.local/irc-gateway/internal/state"
)

func TestPublicScoreboardRanksReturnsAndRoomPrivacy(t *testing.T) {
	f := gameFixture(t)
	for _, p := range []struct{ nick, side, stake string }{{"Bear", "short", "250"}, {"Bull", "long", "100"}} {
		f.success("position-"+p.nick, p.nick, "open", "asset", "NVDA", "side", p.side, "stake", p.stake, "duration", "1m")
	}
	f.applyAt(monday.Add(time.Second), "NVDA", 100)
	f.applyAt(monday.Add(61*time.Second), "NVDA", 110)
	f.success("pending", "Bull", "open", "asset", "Nokia", "side", "short", "stake", "75")
	if _, err := f.Trade(t.Context(), "#other", Player{Mask: "private!user@host", Nick: "Bull"}, "hidden-request-id", map[string]string{"action": "open", "asset": "AAPL", "side": "long", "stake": "100"}, f.nowAt, true); err != nil {
		t.Fatal(err)
	}
	reader, err := state.Reader(f.DB.Dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	s, err := f.Snapshot(t.Context(), reader, "Rizon", f.nowAt)
	if err != nil || len(s.Leagues) != 2 {
		t.Fatal(s, err)
	}
	l := s.Leagues[1]
	if l.Channel != "#room" || len(l.Active) != 1 || l.Active[0].Stake != 7500 || l.Best == nil || l.Best.PnL != 1000 || l.Worst == nil || l.Worst.PnL != -2500 || l.Wins != 1 || l.Losses != 1 || len(l.Recent) != 2 || l.Weekly[0].Nick != "Bull" || l.Wealth[0].Equity != 1001000 {
		t.Fatal(l)
	}
	if other := s.Leagues[0]; other.Channel != "#other" || len(other.Weekly) != 1 || other.Weekly[0].Gain != 0 || other.Best != nil {
		t.Fatal(other)
	}
	b, _ := json.Marshal(s)
	for _, secret := range []string{"private!user@host", "hidden-request-id", "CloseRequest", "stake_usd"} {
		if strings.Contains(string(b), secret) {
			t.Fatal("unexpected private field", secret)
		}
	}
}
