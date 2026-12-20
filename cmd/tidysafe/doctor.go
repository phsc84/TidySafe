package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/pipeline"
)

// cmdDoctor runs the startup checks read-only and prints one line per check (§6.7). The checks
// S6, S8 and S9 are about the daemon user, so run it as: sudo -u tidysafe tidysafe doctor.
// Run as the admin user it skips S5–S10 and S16 and checks S15 (C88, C91).
// Exit 0 when nothing fails (warnings and skips are fine), 1 otherwise.
func cmdDoctor(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	policy := fs.String("policy", defaultPolicy, "policy file")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: tidysafe doctor [--policy PATH]")
		return exitUsage
	}
	loaded, err := config.Load(*policy)
	if err != nil {
		printCheck(stdout, pipeline.CheckResult{ID: "S1", Title: "policy loads strictly and validates", Status: pipeline.CheckFail, Detail: err.Error()})
		return exitError
	}
	uid := os.Getuid()
	fmt.Fprintf(stdout, "tidysafe doctor %s — policy %s, uid %d\n", version, *policy, uid)
	if uid == 0 {
		fmt.Fprintln(stdout, "note: running as root; S6, S8 and S9 are checked for the daemon user: sudo -u tidysafe tidysafe doctor")
	}
	results := pipeline.RunChecks(pipeline.CheckEnv{PolicyPath: *policy, Loaded: loaded, UID: uid,
		Prober: pipeline.NewProber(loaded.Policy), Doctor: true})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	denv := pipeline.DoctorEnv{Policy: loaded.Policy, UID: uid}
	denv.Home, _ = os.UserHomeDir()
	raw, statusErr := control.Call(ctx, loaded.Policy.Control.Socket, "status", nil)
	if statusErr == nil {
		var st pipeline.StatusResult
		if json.Unmarshal(raw, &st) == nil {
			denv.DaemonUp, denv.Ingest = true, st.Ingest
		}
	}
	results = append(results, pipeline.DoctorOnlyChecks(denv)...)
	sort.SliceStable(results, func(i, j int) bool { return checkNumber(results[i].ID) < checkNumber(results[j].ID) })
	fails := 0
	for _, r := range results {
		printCheck(stdout, r)
		if r.Status == pipeline.CheckFail {
			fails++
		}
	}
	if statusErr == nil {
		fmt.Fprintln(stdout, "daemon: running")
	} else {
		fmt.Fprintln(stdout, daemonLine(statusErr, uid))
	}
	if fails > 0 {
		fmt.Fprintf(stdout, "%d check(s) failed\n", fails)
		return exitError
	}
	fmt.Fprintln(stdout, "all checks passed")
	return exitOK
}

// checkNumber is 16 for "S16": doctor prints the checks in their order of §6.7.
func checkNumber(id string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(id, "S"))
	return n
}

func printCheck(w io.Writer, r pipeline.CheckResult) {
	line := fmt.Sprintf("%-4s %-4s %s", r.ID, r.Status, r.Title)
	if r.Detail != "" {
		line += " — " + r.Detail
	}
	if r.Status == pipeline.CheckFail {
		line += " [" + r.OnFail + "]"
	}
	fmt.Fprintln(w, line)
}

// daemonLine is doctor's last line when status failed (§6.7, C88): a user the daemon may not
// answer (control.allowed_uids holds the admin user, not the daemon user) is no error.
func daemonLine(err error, uid int) string {
	var ce *control.Error
	if errors.As(err, &ce) && ce.Code == control.CodeForbidden {
		return fmt.Sprintf("daemon: status only for the admin user (uid %d may not ask)", uid)
	}
	return fmt.Sprintf("daemon: not running (%v)", err)
}
