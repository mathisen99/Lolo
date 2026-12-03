package trading

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

func (s *Service) tradegateReports(ctx context.Context) ([]string, error) {
	body, err := s.get(ctx, "GET", s.tradegateURL+"/api/DGAT-posttrade", nil, false)
	if err != nil {
		return nil, err
	}
	var index struct{ CurrentFiles []string }
	if err := json.Unmarshal(body, &index); err != nil {
		return nil, err
	}
	files := slices.DeleteFunc(index.CurrentFiles, func(name string) bool { _, err := tradegate.fileTime(name); return err != nil })
	if len(files) == 0 {
		return nil, errors.New("missing Tradegate minute index")
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}

func (s *Service) tradegateReport(ctx context.Context, file string) ([]Tick, error) {
	minute, err := tradegate.fileTime(file)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", s.tradegateURL+"/api/download/"+file, nil)
	if err != nil {
		return nil, err
	}
	client := *s.stockHTTP
	// The exchange redirects each file to short-lived signed object storage.
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) != 1 || r.URL.Scheme != "https" || r.URL.Host != "storage.googleapis.com" || r.URL.User != nil || r.URL.Path != "/mv-cef-prod-europe-west3-private-min-by-min-files/DGAT/"+file {
			return http.ErrUseLastResponse
		}
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("Tradegate report request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("Tradegate report unavailable")
	}
	compressed, err := gzip.NewReader(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	defer compressed.Close()
	const limit = 32 << 20
	body, err := io.ReadAll(io.LimitReader(compressed, limit+1))
	if err != nil {
		return nil, err
	}
	if len(body) > limit {
		return nil, errors.New("oversize Tradegate minute")
	}
	return parseTradegate(body, minute, s.now().UTC())
}

// Each line is a separate transaction. Only ordinary on-venue EUR share trades
// in the file's exchange minute may price a position.
func parseTradegate(body []byte, minute, observed time.Time) ([]Tick, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	var ticks []Tick
	var ids []string
	cancelled := map[string]bool{}
	for {
		var row struct {
			RTS                           int
			InstrumentIdentificationCode  string
			VenueOfExecution              string
			PriceCurrency                 string
			PriceNotation                 string
			Flags                         string
			TransactionIdentificationCode string
			TradingDateAndTime            time.Time
			Price                         json.RawMessage
		}
		if err := dec.Decode(&row); err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
		id := row.TransactionIdentificationCode
		if row.RTS != 1 || row.VenueOfExecution != "XGAT" || id == "" {
			continue
		}
		if strings.Contains(row.Flags, "CANC") || strings.Contains(row.Flags, "AMND") {
			cancelled[id] = true
			continue
		}
		if row.PriceCurrency != "EUR" || row.PriceNotation != "MONE" || (row.Flags != "" && row.Flags != "ALGO") {
			continue
		}
		asset, ok := resolve(row.InstrumentIdentificationCode)
		at := row.TradingDateAndTime.UTC()
		if !ok || asset.Venue != "XGAT" || at.Truncate(time.Minute) != minute || at.After(observed) {
			continue
		}
		n, ok := scaled(string(row.Price), 100000000)
		if !ok {
			continue
		}
		ticks = append(ticks, Tick{Asset: asset.ISIN, Venue: asset.Venue, Currency: asset.Currency, At: at, Observed: observed, Price: Price(n)})
		ids = append(ids, id)
	}
	eligible := ticks[:0]
	for idx, t := range ticks {
		if !cancelled[ids[idx]] {
			eligible = append(eligible, t)
		}
	}
	slices.SortStableFunc(eligible, func(a, b Tick) int { return a.At.Compare(b.At) })
	return eligible, nil
}
