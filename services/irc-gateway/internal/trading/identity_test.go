package trading

import (
	"io"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
	"testing"
	"time"
)

func TestRecoverSplitWallet(t *testing.T) {
	f := gameFixture(t)
	old := Player{Mask: "player!ident@old.example", Nick: "Player"}
	current := Player{Mask: "player!ident@new.example", Nick: "Player", Account: "registered"}
	call := func(room string, p Player, id string, args map[string]string) v1.ToolResult {
		t.Helper()
		r, err := f.Trade(t.Context(), room, p, id, args, f.nowAt, true)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	open := map[string]string{"action": "open", "asset": "BTC", "stake": "100", "side": "long"}
	if got := call("#room", old, "first", open); got.Status != "ok" {
		t.Fatal(got)
	}
	f.nowAt = f.nowAt.Add(time.Minute)
	f.applyAt(f.nowAt, "BTC", 5000_00000000)
	portfolio := map[string]string{"action": "portfolio"}
	if got := call("#room", current, "before", portfolio); got.Status != "game_wallet_recovery_needed" {
		t.Fatal(got)
	}
	// Simulate the duplicate enrolled by a previous gateway.
	for _, q := range []string{"INSERT INTO paper_members SELECT network,room,?,nick FROM paper_members", "INSERT INTO paper_accounts(network,room,person,nick,week,cash) SELECT network,room,?,nick,week,1000000 FROM paper_accounts"} {
		if _, err := f.DB.Exec(q, current.Mask); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"--room", "#room", "--account", "registered", "--keep", "1", "--retire", "2"}
	recover := func(apply bool) error {
		a := args
		if apply {
			a = append(a, "--apply")
		}
		return RecoverWallet(t.Context(), f.DB, a, io.Discard)
	}
	if err := recover(false); err != nil {
		t.Fatal(err)
	}
	if got := call("#room", current, "after-preview", portfolio); got.Status != "game_wallet_recovery_needed" {
		t.Fatal(got)
	}
	if _, err := f.DB.Exec("UPDATE paper_accounts SET cash=1 WHERE id=2"); err != nil {
		t.Fatal(err)
	}
	if err := recover(true); err == nil {
		t.Fatal("retired a used wallet")
	}
	if _, err := f.DB.Exec("UPDATE paper_accounts SET cash=1000000 WHERE id=2"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := recover(true); err != nil {
			t.Fatal(err)
		}
	}
	got := call("#room", current, "lookup", portfolio)
	if got.Status != "ok" || got.Data.(map[string]any)["total_positions"] != 1 {
		t.Fatal(got)
	}
	reader, err := state.Reader(f.DB.Dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	board, err := f.Snapshot(t.Context(), reader, "Rizon", f.nowAt)
	if err != nil || len(board.Leagues) != 1 || len(board.Leagues[0].Active) != 1 || board.Leagues[0].Active[0].ID != 1 || board.Leagues[0].Active[0].Nick != "Player" {
		t.Fatal(board, err)
	}
	current.Mask = "player!ident@next.example"
	if got := call("#room", current, "first", open); got.Status != "ok" {
		t.Fatal(got)
	}
	var orders int
	if err := f.DB.QueryRow("SELECT count(*) FROM paper_orders").Scan(&orders); err != nil || orders != 1 {
		t.Fatal(orders, err)
	}
	for _, p := range []Player{old, {Mask: current.Mask, Nick: "Player", Account: "other"}} {
		if got := call("#room", p, "close", map[string]string{"action": "close", "id": "1"}); got.Status != "game_wallet_recovery_needed" {
			t.Fatal(got)
		}
	}
	if got := call("#else", current, "other", portfolio); got.Status != "ok" || got.Data.(map[string]any)["total_positions"] != 0 {
		t.Fatal(got)
	}
	if got := call("#room", current, "close", map[string]string{"action": "close", "id": "1"}); got.Status != "ok" {
		t.Fatal(got)
	}
}
