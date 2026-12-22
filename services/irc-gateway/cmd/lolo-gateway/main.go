package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/addressing"
	"lolo.local/irc-gateway/internal/control"
	"lolo.local/irc-gateway/internal/irc"
	"lolo.local/irc-gateway/internal/state"
	"lolo.local/irc-gateway/internal/trading"
	"lolo.local/irc-gateway/internal/workerclient"
)

func trace(dir string, args []string) error {
	if len(args) == 1 && args[0] == "stop" {
		return control.Send(dir, control.Request{})
	}
	if len(args) != 4 || args[0] != "start" || args[2] != "--for" || !addressing.Channel(args[1]) {
		return errors.New("usage: lolo-gateway trace start '#channel' --for 10m | trace stop")
	}
	d, err := time.ParseDuration(args[3])
	if err != nil || d < time.Second || d > time.Hour {
		return errors.New("choose a trace duration from 1s through 1h")
	}
	return control.Send(dir, control.Request{Channel: args[1], Seconds: int(d / time.Second)})
}
func main() {
	if err := run(os.Args[1:]); err != nil {
		slog.Error("Gateway stopped", "error", err)
		os.Exit(1)
	}
}
func run(args []string) error {
	dir := state.Directory()
	if len(args) > 0 && args[0] == "trace" {
		return trace(dir, args[1:])
	}
	wallet := len(args) >= 2 && args[0] == "wallet" && args[1] == "recover"
	if len(args) > 0 && !wallet && (len(args) != 3 || args[0] != "owner" || (args[1] != "rebind" && args[1] != "claim")) {
		return errors.New("usage: lolo-gateway [trace ... | owner claim|rebind 'nick!ident@host']")
	}
	cfg, err := irc.ConfigFromEnv()
	if err != nil {
		return err
	}
	unlock, err := state.Lock(dir)
	if err != nil {
		return err
	}
	defer unlock()
	host, _, _ := net.SplitHostPort(cfg.Address)
	runID := rand.Text()[:12]
	db, err := state.Open(dir, strings.ToLower(host), runID, cfg.InitialChannel)
	if err != nil {
		return err
	}
	defer db.Close()
	if wallet {
		return trading.RecoverWallet(context.Background(), db, args[2:], os.Stdout)
	}
	if len(args) > 0 {
		mapping, err := db.CaseMapping()
		if err != nil {
			return err
		}
		mask, ok := addressing.Mask(args[2], mapping)
		if !ok {
			return errors.New("an exact IRC identity is required")
		}
		if args[1] == "claim" {
			if err := db.PrepareClaim(); err != nil {
				return err
			}
			pass, err := os.ReadFile(db.ClaimFile())
			if err != nil {
				return errors.New("owner already claimed or claim unavailable")
			}
			return db.Claim(state.Actor{Mask: mask}, strings.TrimSpace(string(pass)))
		}
		return db.Rebind(mask)
	}
	if err = db.PrepareClaim(); err != nil {
		return err
	}
	if err = db.Prune(time.Now()); err != nil {
		return err
	}
	if err = db.BeginRun(); err != nil {
		return err
	}
	pass, err := os.ReadFile(db.ClaimFile())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tokens := []string{cfg.Pass, cfg.CryptoKey, strings.TrimSpace(string(pass))}
	if cfg.Bouncer != nil {
		tokens = append(tokens, cfg.Bouncer.Password)
	}
	t := control.New(tokens...)
	j := state.StartJournal(db, os.Stderr)
	defer j.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	shut, err := t.Listen(dir, func(ch string) {
		msg := "Channel trace stopped"
		if ch != "" {
			msg = "Temporary channel trace started"
		}
		j.Emit(state.Event{Component: "logging", Name: "trace.changed", Summary: msg, Level: "INFO", Channel: ch})
	})
	if err != nil {
		_ = db.Phase("failed")
		return err
	}
	defer shut()
	life, finish := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		heartbeat := time.NewTicker(5 * time.Second)
		defer heartbeat.Stop()
		prune := time.NewTicker(5 * time.Minute)
		defer prune.Stop()
		for {
			select {
			case <-life.Done():
				return
			case <-heartbeat.C:
				if err := db.Heartbeat(); err != nil {
					slog.Error("Heartbeat failed", "error", err)
				}
			case now := <-prune.C:
				if err := db.Prune(now); err != nil {
					slog.Error("Retention failed", "error", err)
				}
			}
		}
	}()
	g := irc.Gateway{Worker: workerclient.New(v1.Socket()), Config: cfg, DB: db, Journal: j, Trace: t}
	j.Emit(state.Event{Level: "INFO", Component: "gateway", Name: "run.start", Summary: "Gateway started"})
	err = g.Run(ctx)
	finish()
	<-done
	phase := "stopped"
	if err != nil {
		phase = "failed"
	}
	j.Emit(state.Event{Level: "INFO", Component: "gateway", Name: "run.end", Summary: "Gateway " + phase})
	if e := db.Phase(phase); e != nil {
		return fmt.Errorf("record final status: %w", e)
	}
	return err
}
