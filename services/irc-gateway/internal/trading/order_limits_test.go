package trading

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestPlacementCapsAndRiskReceipts(t *testing.T) {
	f := gameFixture(t)
	f.nowAt = monday.Add(time.Nanosecond)
	short := []string{"asset", "NOKIA", "side", "short", "stake", "250", "leverage", "10"}
	quick := []string{"asset", "BTC", "side", "up", "stake", "1"}
	open := f.success("position", "A", "open", short...)
	if notice := open["risk_notice"].(string); !strings.Contains(notice, "$250.00 stake") || !strings.Contains(notice, "10% rise from entry") {
		t.Fatal(notice)
	}
	for i := 1; i < ordersPerMinute; i++ {
		if receipt := f.success(fmt.Sprint(i), "A", "bet", quick...); receipt["risk_notice"] != nil {
			t.Fatal(receipt)
		}
	}
	if again := f.success("position", "A", "open", short...); again["id"] != open["id"] || again["risk_notice"] != open["risk_notice"] {
		t.Fatal("retry changed the order")
	}
	f.success("exit", "A", "close", "id", "1")
	f.applyAt(monday.Add(time.Second), "NOKIA", 100)
	f.nowAt = monday.Add(time.Minute)
	limited := f.act("burst", "A", "bet", quick...)
	if limited["status"] != "game_order_rate_limit" || limited["data"].(map[string]any)["retry_at"] != f.nowAt.Add(time.Nanosecond).Format(time.RFC3339Nano) {
		t.Fatal(limited)
	}
	if p := f.success("cash", "A", "portfolio"); p["available_usd"] != "9996.00" {
		t.Fatal(p)
	}
	f.success("other-player", "B", "bet", quick...)
	r, err := f.Trade(t.Context(), "#elsewhere", Player{Mask: "A", Nick: "A"}, "other-room", map[string]string{"action": "open", "asset": "NOKIA", "stake": "100", "side": "long"}, f.nowAt, true)
	if err != nil || r.Status != "ok" || r.Data.(map[string]any)["risk_notice"] != nil {
		t.Fatal(r, err)
	}
	f.nowAt = f.nowAt.Add(time.Nanosecond)
	for i := range ordersPerMinute {
		f.success(fmt.Sprintf("next-%d", i), "A", "open", short...)
	}
	f.nowAt = f.nowAt.Add(time.Minute)
	last := f.success("tenth", "A", "open", short...)
	// Both filled positions and still-pending orders count. Limits survive a restart.
	f.applyAt(f.nowAt.Add(time.Second), "NOKIA", 100)
	f.Service = New(f.DB, "test")
	if v := f.act("overflow", "A", "bet", quick...); v["status"] != "game_active_order_limit" {
		t.Fatal(v)
	}
	id := fmt.Sprint(last["id"])
	f.success("protect", "A", "stop", "id", id, "stop", "2%")
	f.success("free-slot", "A", "close", "id", id)
	f.applyAt(f.nowAt.Add(time.Second), "NOKIA", 100)
	f.success("replacement", "A", "bet", quick...)
}

func TestConcurrentPlacementBurst(t *testing.T) {
	f := gameFixture(t)
	results := make(chan string, 12)
	for i := range cap(results) {
		go func() {
			r, err := f.Trade(t.Context(), "#room", Player{Mask: "A", Nick: "A"}, fmt.Sprint(i), map[string]string{"action": "bet", "asset": "BTC", "side": "up", "stake": "1"}, monday, true)
			if err != nil {
				t.Error(err)
			}
			results <- r.Status
		}()
	}
	counts := map[string]int{}
	for range cap(results) {
		counts[<-results]++
	}
	if counts["ok"] != ordersPerMinute || counts["game_order_rate_limit"] != cap(results)-ordersPerMinute {
		t.Fatal(counts)
	}
	if p := f.success("after", "A", "portfolio"); p["available_usd"] != "9995.00" {
		t.Fatal(p)
	}
}
