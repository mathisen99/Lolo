package trading

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	v1 "lolo.local/contracts/v1"
)

// An unknown bare ticker may identify both a company and a token. The model
// can use discovery and return the selected, market-qualified identifier.
func lookupInstrument(name string) (Instrument, bool) {
	name = strings.TrimSpace(name)
	prefix, value, qualified := strings.Cut(strings.ToUpper(name), ":")
	if qualified {
		if prefix == "STOCK" {
			parts := strings.Split(value, ":")
			if !isinPattern.MatchString(parts[0]) {
				return Instrument{}, false
			}
			i, _ := resolve(parts[0])
			switch len(parts) {
			case 1:
				return i, true
			case 3:
				if len(parts[1]) == 4 && len(parts[2]) == 3 && coinPattern.MatchString(parts[1]) && coinPattern.MatchString(parts[2]) {
					i.Playable = i.Playable && i.Venue == parts[1] && i.Currency == parts[2]
					i.Venue, i.Currency = parts[1], parts[2]
					return i, true
				}
			}
			return Instrument{}, false
		}
		if prefix == "CRYPTO" && coinPattern.MatchString(value) {
			i, _ := resolve(value)
			if i.Code == value && i.ISIN == "" {
				return i, true
			}
			return Instrument{Code: value, Currency: "USD", Venue: "Live Coin Watch"}, true
		}
		return Instrument{}, false
	}
	i, ok := resolve(name)
	return i, ok && (i.Name != "" || i.ISIN != "")
}

func (s *Service) stockDirectory(ctx context.Context) ([]Instrument, error) {
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	if len(s.directory) > 0 && s.now().Sub(s.directoryAt) < 24*time.Hour {
		return s.directory, nil
	}
	// The regulatory files identify shares by ISIN. Use the exchange's public
	// screener only for names and identifiers. Prices come from trade reports.
	var out []Instrument
	for _, category := range []string{"MAIN_MARKET", "FIRST_NORTH"} {
		endpoint := s.directoryURL + "?category=" + category + "&tableonly=true&page=1&size=2000&lang=en"
		if category == "MAIN_MARKET" {
			endpoint += "&segment=LARGE_CAP&segment=MID_CAP&segment=SMALL_CAP&segment=SPAC"
		}
		b, e := s.get(ctx, "GET", endpoint, nil, false)
		if e != nil {
			if len(out) > 0 {
				break
			}
			if len(s.directory) > 0 {
				return s.directory, nil
			}
			return nil, e
		}
		var page struct {
			Data struct {
				InstrumentListing struct {
					Rows []struct{ FullName, Symbol, ISIN, Currency, MicCode string }
				}
			}
		}
		if e = json.Unmarshal(b, &page); e != nil {
			return nil, e
		}
		for _, row := range page.Data.InstrumentListing.Rows {
			if isinPattern.MatchString(row.ISIN) && row.FullName != "" {
				out = append(out, Instrument{Name: row.FullName, Code: row.Symbol, ISIN: row.ISIN, Venue: row.MicCode, Currency: row.Currency})
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("empty stock directory")
	}
	s.directory = out
	s.directoryAt = s.now()
	return out, nil
}

type searchHit struct {
	Instrument
	ID string `json:"asset_id"`
}

func (s *Service) search(ctx context.Context, query, class string) v1.ToolResult {
	if class != "" && class != "stock" && class != "crypto" {
		return bad()
	}
	q := strings.ToUpper(strings.TrimSpace(query))
	if code, ok := instrumentAliases[q]; ok {
		q = code
	}
	hits := []searchHit{}
	seen := map[string]bool{}
	add := func(i Instrument) {
		id := "crypto:" + i.Code
		if i.ISIN != "" {
			id = "stock:" + i.ISIN
			if i.Venue != "" && i.Currency != "" {
				id += ":" + i.Venue + ":" + i.Currency
			}
		}
		if len(hits) >= 20 || seen[id] || class == "stock" && i.ISIN == "" || class == "crypto" && i.ISIN != "" {
			return
		}
		if q != "" && !strings.Contains(strings.ToUpper(i.Name+" "+i.Code+" "+i.ISIN), q) {
			return
		}
		seen[id] = true
		hits = append(hits, searchHit{i, id})
	}
	for _, i := range instruments {
		add(i)
	}
	var sourceErr error
	known, exact := resolve(q)
	if q != "" && !(exact && known.Name != "" && len(hits) > 0) {
		if class != "crypto" {
			catalog, err := s.stockDirectory(ctx)
			if err != nil {
				sourceErr = err
			}
			for _, i := range catalog {
				add(i)
			}
			if isinPattern.MatchString(q) && len(hits) == 0 {
				i, _ := resolve(q)
				t, e := s.stockQuote(ctx, i)
				if e == nil {
					i.Venue, i.Currency = t.Venue, t.Currency
					add(i)
				}
			}
		}
		if class != "stock" && s.key != "" {
			var coins []Coin
			err := s.coins(ctx, "/coins/list", map[string]any{"currency": "USD", "sort": "rank", "order": "ascending", "limit": 100, "meta": true}, &coins, false)
			if err != nil {
				sourceErr = err
			}
			for _, c := range coins {
				add(Instrument{Code: c.Code, Name: c.Name, Venue: "Live Coin Watch", Currency: "USD"})
			}
			if coinPattern.MatchString(q) && !seen["crypto:"+q] {
				matches, e := s.coinMap(ctx, []string{q}, false)
				if e != nil {
					sourceErr = e
				}
				for _, c := range matches {
					add(Instrument{Code: c.Code, Name: c.Name, Venue: "Live Coin Watch", Currency: "USD"})
				}
			}
		} else if class == "crypto" && s.key == "" {
			sourceErr = noKey
		}
	}
	if len(hits) == 0 && sourceErr != nil {
		return failure(sourceErr)
	}
	return v1.ToolResult{Status: "ok", Count: len(hits), Data: hits}
}
