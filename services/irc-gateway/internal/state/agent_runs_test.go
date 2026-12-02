package state

import (
	"errors"
	"lolo.local/contracts/modelpolicy"
	v1 "lolo.local/contracts/v1"
	"sync"
	"testing"
	"time"
)

func TestGrantReservationAndAuthority(t *testing.T) {
	s, err := Open(t.TempDir(), "net", "run", "#test-room")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	owner := Actor{Mask: "own!i@host"}
	mask := "mira!i@host"
	p := modelpolicy.Profile{Model: modelpolicy.Astra, Effort: "medium"}
	if _, err = s.Exec("INSERT INTO users VALUES(?,?,'owner')", s.Network, owner.Mask); err != nil {
		t.Fatal(err)
	}
	if err = s.ModelChange(Actor{Mask: "own!i@other"}, mask, "grant", p, "1", "manual"); !errors.Is(err, ErrDenied) {
		t.Fatal(err)
	}
	if err = s.ModelChange(owner, mask, "grant", p, "1", "manual"); err != nil {
		t.Fatal(err)
	}
	if err = s.ModelChange(owner, "", "default", p, "", ""); err != nil {
		t.Fatal(err)
	}
	if d, e := s.ModelDefault(); d != p || e != nil {
		t.Fatal(d, e)
	}
	for _, id := range []string{"q1", "q2"} {
		if err = s.BillRequest(id, mask, "#c", time.Now()); err != nil {
			t.Fatal(err)
		}
		if err = s.RegisterAgent(id, "mira!i@other", modelpolicy.Launch{Agent: "main", Profile: p}, false, 0); !errors.Is(err, ErrDenied) {
			t.Fatal(err)
		}
		if err = s.RegisterAgent(id, mask, modelpolicy.Launch{Agent: "main", Profile: p}, false, 0); err != nil {
			t.Fatal(err)
		}
	}
	makeEvent := func(q, a, id string) v1.MeterEvent {
		return v1.MeterEvent{RequestID: q, Agent: a, ID: id, Model: p.Model, Effort: p.Effort, Phase: "begin", Kind: "openai.chat"}
	}
	var wg sync.WaitGroup
	ok := make(chan string, 2)
	for _, id := range []string{"q1", "q2"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := s.Meter(makeEvent(id, "main", "paid"))
			if err == nil {
				ok <- id
			} else if !errors.Is(err, ErrDenied) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if len(ok) != 1 {
		t.Fatalf("authorized %d questions", len(ok))
	}
	winner := <-ok
	if err = s.RegisterAgent(winner, mask, modelpolicy.Launch{Agent: "child", Parent: "main", Profile: p}, false, 0); err != nil {
		t.Fatal(err)
	}
	child := makeEvent(winner, "child", "childcall")
	if err = s.Meter(child); err != nil {
		t.Fatal(err)
	}
	root := makeEvent(winner, "main", "paid")
	root.Phase = "finish"
	root.Status = "rejected"
	if err = s.Meter(root); err != nil {
		t.Fatal(err)
	}
	grants, err := s.ModelGrants(mask)
	if err != nil || len(grants) != 1 || grants[0].Remaining != 0 || grants[0].Uncertain != 1 {
		t.Fatal("pending submission must retain the last use", grants, err)
	}
	child.Phase = "finish"
	child.Status = "rejected"
	if err = s.Meter(child); err != nil {
		t.Fatal(err)
	}
	grants, err = s.ModelGrants(mask)
	if err != nil || len(grants) != 1 || grants[0].Remaining != 1 {
		t.Fatal(grants, err)
	}
	if err = s.Meter(makeEvent(winner, "main", "paid")); err != nil {
		t.Fatal(err)
	}
	grants, err = s.ModelGrants(mask)
	if err != nil || len(grants) != 1 || grants[0].Remaining != 1 {
		t.Fatal("replayed admission spent a second use", grants, err)
	}
	if err = s.ModelChange(owner, mask, "revoke", p, "", ""); err != nil {
		t.Fatal(err)
	}
	if err = s.Meter(makeEvent(winner, "main", "after_revoke")); !errors.Is(err, ErrDenied) {
		t.Fatal(err)
	}
}
