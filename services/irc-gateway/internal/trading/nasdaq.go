package trading

import (
	"bufio"
	"bytes"
	"context"

	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
)

func (s *Service) nordicReports(ctx context.Context) ([]string, error) {
	body, e := s.get(ctx, "GET", s.stockURL+"/api/regulatory/trade-reports?type=POST_TRADE&assetClass=EQUITY", nil, false)
	if e != nil {
		return nil, e
	}
	var r struct{ Reports []string }
	if e = json.Unmarshal(body, &r); e != nil {
		return nil, e
	}
	r.Reports = slices.DeleteFunc(r.Reports, func(f string) bool {
		_, err := nordic.fileTime(f)
		return !strings.HasPrefix(f, string(nordic)) || err != nil
	})
	slices.Sort(r.Reports)
	return r.Reports, nil
}
func (s *Service) nordicReport(ctx context.Context, file string) ([]Tick, error) {
	b, e := s.get(ctx, "GET", s.stockURL+"/api/regulatory/trade-report/download?type=POST_TRADE&assetClass=EQUITY&fileName="+url.QueryEscape(file), nil, false)
	if e != nil {
		return nil, e
	}
	ticks, err := parseReport(b)
	observed := s.now().UTC()
	for idx := range ticks {
		ticks[idx].Observed = observed
	}
	return ticks, err
}
func parseReport(b []byte) ([]Tick, error) {
	br := bufio.NewReader(bytes.NewReader(b))
	line, e := br.ReadString('\n')
	if e != nil {
		return nil, e
	}
	if strings.TrimSpace(strings.TrimPrefix(line, "\uFEFF")) != `"sep=;"` {
		return nil, errors.New("missing CSV separator")
	}
	r := csv.NewReader(br)
	r.Comma = ';'
	head, e := r.Read()
	// Nasdaq publishes just the separator directive for a minute with no trades.
	if e == io.EOF {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	index := map[string]int{}
	for n, h := range head {
		index[h] = n
	}
	for _, h := range []string{"Trading date and time", "Instrument identification code", "Price", "Price currency", "Price notation", "Venue of execution", "Trading system", "Flags", "Transaction identification code"} {
		if _, ok := index[h]; !ok {
			return nil, errors.New("unrecognized report columns")
		}
	}
	var ticks []Tick
	cancelled := map[string]bool{}
	type trade struct {
		t  Tick
		id string
	}
	var trades []trade
	for {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		cell := func(key string) string { return row[index[key]] }
		flags := cell("Flags")
		id := cell("Venue of execution") + cell("Transaction identification code")
		if strings.Contains(flags, "CANC") {
			cancelled[id] = true
			continue
		}
		if cell("Trading system") != "CLOB" || cell("Price notation") != "MONE" || strings.Contains(flags, "AMND") {
			continue
		}
		isin := cell("Instrument identification code")
		at, e := time.Parse(time.RFC3339Nano, cell("Trading date and time"))
		p, ok := scaled(cell("Price"), 100000000)
		if e != nil || !ok || !isinPattern.MatchString(isin) {
			continue
		}
		trades = append(trades, trade{Tick{Asset: isin, At: at.UTC(), Price: Price(p), Venue: cell("Venue of execution"), Currency: cell("Price currency")}, id})
	}
	for _, tr := range trades {
		if !cancelled[tr.id] {
			ticks = append(ticks, tr.t)
		}
	}
	sort.SliceStable(ticks, func(i, j int) bool { return ticks[i].At.Before(ticks[j].At) })
	return ticks, nil
}
