package meter

import (
	"context"
	"testing"
)

func TestSharedOutputReservationsAndCancellation(t *testing.T) {
	b := NewBudget(3500, 2, 1)
	a, ok := b.reserve(2000, 1024)
	if !ok || a != 2000 {
		t.Fatal(a, ok)
	}
	n, ok := b.reserve(2000, 1024)
	if !ok || n != 476 {
		t.Fatal(n, ok)
	}
	if _, ok = b.reserve(500, 1024); ok {
		t.Fatal("child consumed synthesis reserve")
	}
	b.refund(100)
	n, ok = b.reserve(1024, 0)
	if !ok || n != 1024 {
		t.Fatal(n, ok)
	}
	if !b.Tool() || !b.Tool() || b.Tool() || !b.Round() || b.Round() {
		t.Fatal("shared tool budget")
	}
	var releases []func()
	for range cap(responseSlots) {
		done, err := slot(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, done)
	}
	defer func() {
		for _, release := range releases {
			release()
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := slot(ctx); err == nil {
		t.Fatal("cancelled queued call received a slot")
	}
}
