package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/secrets"
	"github.com/phsc84/tidysafe/internal/ui"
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
	// The port first: without the web UI the daemon does not start (§18.1). S13 has checked that
	// ui.bind is 127.0.0.1 before anything is served.
	p := loaded.Policy
	if _, err := ui.NewGuard(p.UI.Bind, ""); err != nil {
		logger.Error("daemon did not start", "error", err.Error())
		fmt.Fprintf(stderr, "tidysafe daemon: %v\n", err)
		return exitError
	}
	ln, err := net.Listen("tcp4", p.UI.Bind)
	if err != nil {
		logger.Error("daemon did not start", "error", err.Error())
		fmt.Fprintf(stderr, "tidysafe daemon: web UI: %v\n", err)
		return exitError
	}
	defer ln.Close()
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
	rc := exitOK
	webDone := make(chan struct{})
	web, err := ui.New(ui.Options{Backend: d, Bind: p.UI.Bind, Version: version, Policy: *policy, Clock: clock.System{}, Logger: logger,
		Secrets: func() (*secrets.File, error) { return secrets.Load(p.Secrets.File, os.Getuid()) }})
	go func() {
		defer close(webDone)
		if err == nil {
			err = web.Serve(ctx, ln)
		}
		if err != nil { // launchd starts the daemon again
			logger.Error("web UI stopped", "error", err.Error())
			stopSignal.Store("ui_failed")
			rc = exitError
			cancel()
		}
	}()
	d.Run(ctx, func() string { return stopSignal.Load().(string) })
	<-webDone
	logger.Info("daemon stopped")
	return rc
}

// logLevel: debug output with TIDYSAFE_DEBUG=1 (§22.2).
func logLevel() slog.Level {
	if os.Getenv("TIDYSAFE_DEBUG") == "1" {
		return slog.LevelDebug
	}
	return slog.LevelInfo
}
