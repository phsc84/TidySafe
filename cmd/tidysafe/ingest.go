package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os/signal"
	"syscall"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/ingest"
)

// cmdIngest runs the ingest agent (LaunchAgent of the admin user, §22.4) until SIGTERM or
// SIGINT; the file in progress is finished first. It logs to stderr (App. F).
func cmdIngest(args []string, stderr io.Writer) int {
	fl, policy := newFlags("ingest", io.Discard)
	if err := fl.Parse(args); err != nil || fl.NArg() != 0 {
		return usageErr(stderr, "tidysafe ingest [--policy PATH]")
	}
	logger := slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: logLevel()}))
	loaded, err := config.Load(*policy)
	if err != nil {
		fmt.Fprintf(stderr, "tidysafe ingest: %v\n", err)
		return exitError
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	logger.Info("ingest agent started", "version", version)
	ingest.New(ingest.Options{PolicyPath: *policy, Loaded: loaded, Version: version, Logger: logger}).Run(ctx)
	logger.Info("ingest agent stopped")
	return exitOK
}
