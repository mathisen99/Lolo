package trading

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"lolo.local/irc-gateway/internal/addressing"
	"lolo.local/irc-gateway/internal/state"
)

// RecoverWallet accepts a network account independently verified by the local operator.
func RecoverWallet(ctx context.Context, db *state.Store, args []string, output io.Writer) error {
	f := flag.NewFlagSet("wallet recover", flag.ContinueOnError)
	room := f.String("room", "", "IRC channel")
	account := f.String("account", "", "verified network account")
	keep := f.Int64("keep", 0, "wallet ID to retain")
	retire := f.Int64("retire", 0, "optional untouched duplicate wallet ID")
	apply := f.Bool("apply", false, "commit the checked recovery")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || !addressing.Channel(*room) || *account == "" || len(*account) > 128 || strings.ContainsAny(*account, " *!?@,\r\n\t") || *keep < 1 || *retire < 0 || *keep == *retire {
		return errors.New("usage: wallet recover --room '#channel' --account verified-account --keep wallet-id [--retire duplicate-id] [--apply]")
	}
	mapping, err := db.CaseMapping()
	if err != nil {
		return err
	}
	key := addressing.Fold(*room, mapping)
	acct := addressing.Fold(*account, mapping)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var done bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM paper_recoveries WHERE network=? AND room=? AND account=? AND kept=? AND retired=?)", db.Network, key, acct, *keep, *retire).Scan(&done); err != nil {
		return err
	}
	if done {
		fmt.Fprintln(output, "Wallet recovery already applied.")
		return nil
	}
	personFor := func(id int64) (string, error) {
		var person string
		err := tx.QueryRow("SELECT person FROM paper_accounts WHERE network=? AND room=? AND id=?", db.Network, key, id).Scan(&person)
		return person, err
	}
	person, err := personFor(*keep)
	if err != nil {
		return err
	}
	live := person
	if *retire != 0 {
		live, err = personFor(*retire)
		if err != nil {
			return err
		}
		original, _, _ := strings.Cut(person, "@")
		current, _, _ := strings.Cut(live, "@")
		if original != current || live == person {
			return errors.New("duplicate must have the same legacy nick and ident and a different host")
		}
		var untouched bool
		err = tx.QueryRow(`SELECT a.cash=? AND a.practice=0
			AND NOT EXISTS(SELECT 1 FROM paper_orders WHERE account=a.id)
			AND NOT EXISTS(SELECT 1 FROM paper_scores WHERE account=a.id AND (eligible<>0 OR opening<>? OR closing IS NOT NULL))
			AND NOT EXISTS(SELECT 1 FROM paper_accounts WHERE network=a.network AND room=a.room AND person=a.person AND id<>a.id)
			AND NOT EXISTS(SELECT 1 FROM paper_receipts WHERE network=a.network AND room=a.room AND person=a.person)
			AND NOT EXISTS(SELECT 1 FROM paper_notices WHERE network=a.network AND room=a.room AND person=a.person)
			AND NOT EXISTS(SELECT 1 FROM paper_identities WHERE network=a.network AND room=a.room AND person=a.person)
			FROM paper_accounts a WHERE a.id=?`, startingCash, startingCash, *retire).Scan(&untouched)
		if err != nil {
			return err
		}
		if !untouched {
			return errors.New("duplicate has wallet activity or an existing binding; owner review required")
		}
	}
	var conflict bool
	err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM paper_identities WHERE network=? AND room=? AND ((person=? AND account<>?) OR (account=? AND person<>?)))", db.Network, key, person, acct, acct, person).Scan(&conflict)
	if err != nil {
		return err
	}
	if conflict {
		return errors.New("wallet already bound to another identity")
	}
	if !*apply {
		_, err = fmt.Fprintf(output, "Dry run passed. Keep wallet %d, retire %d, bind verified account in %s.\n", *keep, *retire, *room)
		return err
	}
	if *retire != 0 {
		for _, q := range []string{"DELETE FROM paper_scores WHERE account=?", "DELETE FROM paper_accounts WHERE id=?"} {
			if _, err = tx.Exec(q, *retire); err != nil {
				return err
			}
		}
		if _, err = tx.Exec("DELETE FROM paper_members WHERE network=? AND room=? AND person=?", db.Network, key, live); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`INSERT INTO paper_identities VALUES(?,?,?,?,?) ON CONFLICT(network,room,person) DO UPDATE SET live_mask=excluded.live_mask`, db.Network, key, person, acct, live)
	if err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO paper_recoveries VALUES(?,?,?,?,?)", db.Network, key, acct, *keep, *retire); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	_, err = fmt.Fprintf(output, "Recovery applied to wallet %d.\n", *keep)
	return err
}
