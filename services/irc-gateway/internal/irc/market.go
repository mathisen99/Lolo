package irc

import (
	"encoding/hex"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/lrstanley/girc"
	"lolo.local/irc-gateway/internal/market"
)

var marketZone = func() *time.Location {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		panic(err)
	}
	return zone
}()

func configureMarket(c *Config) error {
	if raw, ok := os.LookupEnv("LOLO_RIZON_MARKET_RECAP"); ok {
		enabled, err := strconv.ParseBool(raw)
		if err != nil {
			return errors.New("LOLO_RIZON_MARKET_RECAP must be a boolean")
		}
		c.MarketDisabled = !enabled
	}
	c.MarketPerson = os.Getenv("LOLO_RIZON_STYLOMETER_PERSON")
	if c.MarketPerson != "" {
		b, err := hex.DecodeString(c.MarketPerson)
		if err != nil || len(b) != 12 {
			return errors.New("invalid Rizon market source pin")
		}
		c.MarketPerson = strings.ToLower(c.MarketPerson)
	}
	return nil
}

func (s *session) marketEnabled(key string) bool {
	c := s.g.Config
	if key != "#robots" || c.MarketDisabled || c.MarketPerson == "" || s.g.DB.Network != "irc.rizon.net" {
		return false
	}
	if c.Bouncer != nil {
		_, network, _ := strings.Cut(c.Bouncer.Username, "/")
		if !strings.EqualFold(network, "rizon") {
			return false
		}
	}
	return s.networkName == "" || strings.EqualFold(s.networkName, "Rizon")
}

// Read baselines before archiving the current message. Queue a recap only after
// that message is durable, so uncertain writes aren't replayed.
func (s *session) marketLine(key, person, text string, e *girc.Event, at, now time.Time) string {
	if !s.marketEnabled(key) || person != s.g.Config.MarketPerson {
		return ""
	}
	b, ok := market.Parse(text)
	if !ok {
		return ""
	}
	if raw, tagged := e.Tags["time"]; tagged {
		stamp, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil || stamp.Before(s.started.Truncate(time.Second)) || now.Sub(stamp) > 2*time.Minute || stamp.After(now.Add(5*time.Second)) {
			return ""
		}
	}
	local := at.In(marketZone)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, marketZone)
	latest := ""
	closes := make(map[string]market.Close)
	wanted := make(map[string]bool, len(b.Quotes))
	for _, q := range b.Quotes {
		wanted[q.Symbol] = true
	}
	duplicate := false
	seen, err := s.g.DB.MarketHistory(person, e.Tags["msgid"], b.Session, day, at, func(stamp time.Time, body string) bool {
		old, ok := market.Parse(body)
		if !ok {
			return true
		}
		sameDay := !stamp.Before(day)
		if sameDay && b.Session == old.Session && (b.Same(old) || (!stamp.After(at) && at.Sub(stamp) < 30*time.Second)) {
			duplicate = true
			return false
		}
		if old.Session != "market close" || !stamp.Before(at) || sameDay && !strings.HasPrefix(b.Session, "afterhours ") {
			return true
		}
		date := stamp.In(marketZone).Format(time.DateOnly)
		if latest == "" {
			latest = date
		}
		for _, q := range old.Quotes {
			if wanted[q.Symbol] && closes[q.Symbol].Date == "" {
				closes[q.Symbol] = market.Close{Date: date, Quote: q}
			}
		}
		// Still inspect today's remaining rows for a duplicate.
		return sameDay || len(closes) < len(wanted)
	})
	if err != nil {
		s.g.log(s.id, "WARN", "market.archive", "Market recap skipped because the archive was unavailable")
		return ""
	}
	if duplicate || seen {
		return ""
	}
	return b.Line(latest, closes, s.channelLineLimit(key, key))
}

// Reserve half of the paced writer queue for other traffic.
func (s *session) sendMarket(line string) {
	if len(s.w.outgoing) >= cap(s.w.outgoing)/2 {
		s.logChannel("#robots", "WARN", "market.busy", "Market recap skipped because the writer was busy")
		return
	}
	s.w.send("PRIVMSG #robots :" + line)
	s.logChannel("#robots", "INFO", "market.queued", "Queued one market moves annotation")
}
