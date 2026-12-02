package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"lolo.local/irc-gateway/internal/dashboard"
	"lolo.local/irc-gateway/internal/state"
)

func main() {
	port := flag.Int("port", 8787, "loopback HTTP port")
	flag.Parse()
	if *port < 1 || *port > 65535 {
		slog.Error("Invalid port")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := dashboard.Serve(ctx, state.Directory(), *port); err != nil {
		slog.Error("Dashboard stopped", "error", err)
		os.Exit(1)
	}
}
