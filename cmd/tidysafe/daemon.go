package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/pipeline"
)

// cmdDaemon runs the daemon (LaunchDaemon, App. F): SIGTERM/SIGINT stop it after the current step,
// SIGHUP reloads the policy (§6.4, §7.4).
func cmdDaemon(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	fs.SetOutput(stderr)
	policy := fs.String("policy", defaultPolicy, "policy file")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: tidysafe daemon [--policy PATH]")
		return exitUsage
	}
	logger := slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: logLevel()}))
	loaded, err := config.Load(*policy) // S1
	if err != nil {
		logger.Error("policy rejected", "error", err.Error())
		return exitError
	}
	// From here on the operational log goes to state/log/tidysafe.log (§22.2).
	logFile := newRotatingLog(filepath.Join(loaded.Policy.Paths.StateDir, "log"), stderr)
	defer logFile.Close()
	logger = slog.New(slog.NewJSONHandler(logFile, &slog.HandlerOptions{Level: logLevel()}))
	for _, w := range loaded.Warnings {
		logger.Warn(w)
	}
	d, err := pipeline.Start(pipeline.Options{PolicyPath: *policy, Loaded: loaded, Version: version, Logger: logger})
	if err != nil {
		logger.Error("daemon did not start", "error", err.Error())
		fmt.Fprintf(stderr, "tidysafe daemon: %v\n", err) // also where launchd and a terminal see it
		return exitError
	}
	logger.Info("daemon started", "version", version, "mode", loaded.Policy.Runtime.Mode)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stopSignal atomic.Value
	stopSignal.Store("unknown")
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	go func() {
		for s := range sigs {
			if s == syscall.SIGHUP {
				go d.Do(ctx, func() (any, error) { return nil, d.Reload("sighup") })
				continue
			}
			stopSignal.Store(s.String())
			cancel()
			return
		}
	}()
	d.Run(ctx, func() string { return stopSignal.Load().(string) })
	logger.Info("daemon stopped")
	return exitOK
}

// logLevel: debug output with TIDYSAFE_DEBUG=1 (§22.2).
func logLevel() slog.Level {
	if os.Getenv("TIDYSAFE_DEBUG") == "1" {
		return slog.LevelDebug
	}
	return slog.LevelInfo
}
