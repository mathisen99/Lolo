package state

import (
	v1 "lolo.local/contracts/v1"
	"testing"
	"time"
)

func TestDurableSpending(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, "libera", "r1", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	const real = "mira!i@cloak"
	for req, mask := range map[string]string{"q": real, "current": real, "other": "mira!i@different"} {
		if err = s.BillRequest(req, mask, "#room", now); err != nil {
			t.Fatal(err)
		}
	}
	record := func(req, id, kind string, e v1.MeterEvent) {
		t.Helper()
		e.ID = id
		e.RequestID = req
		e.Kind = kind
		e.Phase = "begin"
		if err := s.Meter(e); err != nil {
			t.Fatal(err)
		}
		if e.Status == "" {
			return
		}
		e.Phase = "finish"
		for range 2 {
			if err := s.Meter(e); err != nil {
				t.Fatal(err)
			}
		}
	}
	record("q", "1", "openai.web_search", v1.MeterEvent{Status: "measured", Searches: 2, Tokens: []v1.TokenMeter{{Model: "gpt-6.2-sol", Input: 1000, Output: 100}}})
	record("q", "2", "openai.image_generate", v1.MeterEvent{Status: "measured", Units: 1, Tokens: []v1.TokenMeter{{Model: "gpt-image-2.6-sunburst", Image: true, Input: 10, TextInput: 10, Output: 100}, {Model: "gpt-6.2-sol", Input: 20, Output: 10, Reasoning: 5}}})
	record("q", "3", "browserbase.fetch", v1.MeterEvent{Status: "measured", Units: 1})
	record("q", "4", "openai.progress", v1.MeterEvent{})
	record("current", "5", "openai.chat", v1.MeterEvent{Status: "measured", Tokens: []v1.TokenMeter{{Model: "gpt-6.2-sol", Input: 2000}}})
	record("other", "6", "openai.chat", v1.MeterEvent{Status: "unknown"})
	s.Close()
	s, err = Open(dir, "libera", "r2", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r, err := s.Spending(real, now.Add(-time.Hour), now.Add(time.Hour), "current", false)
	if err != nil || r.Requests != 1 || r.KnownListUSD != "0.02619" || r.Unresolved != 1 || r.Input != 1030 || r.Output != 210 || r.BillableSearchFeeUSD != "0.02" || len(r.Models) != 2 || len(r.Activities) != 4 {
		t.Fatalf("%+v %v", r, err)
	}
	all, err := s.Spending("", now.Add(-time.Hour), now.Add(time.Hour), "current", false)
	if err != nil || all.IdentityCount != 2 || all.Requests != 2 || all.Unresolved != 2 {
		t.Fatalf("%+v %v", all, err)
	}
	r, err = s.Spending("mira!i@other", now.Add(-time.Hour), now.Add(time.Hour), "", false)
	if err != nil || r.Requests != 0 || r.KnownListUSD != "0.00" {
		t.Fatal(r, err)
	}
}
