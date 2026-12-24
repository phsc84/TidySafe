// Command tidysafe is the TidySafe daemon and its command-line interface (docs/SPEC-core.md, §17.2).
package main

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"runtime/debug"

	"github.com/phsc84/tidysafe/internal/clock"
)

var version = "dev"

// Exit codes (SPEC §17.3).
const (
	exitOK     = 0
	exitError  = 1
	exitUsage  = 2
	exitVerify = 5
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

// commands are the commands with their arguments; version and help are handled by run.
var commands = map[string]func(args []string, stdout, stderr io.Writer) int{
	"verify-log": cmdVerifyLog,
	"llm-check":  cmdLLMCheck,
	"secrets":    cmdSecrets,
	"daemon":     func(args []string, _, stderr io.Writer) int { return cmdDaemon(args, stderr) },
	"doctor":     cmdDoctor,
	"status":     cmdStatus,
	"stop": func(args []string, stdout, stderr io.Writer) int {
		return cmdStop(args, stdout, stderr, clock.System{})
	},
	"resume":        cmdResume,
	"reindex":       cmdReindex,
	"run":           cmdRunOnce,
	"retry":         cmdRetry,
	"undo":          cmdUndo,
	"index-archive": cmdIndexArchive,
	"ingest":        func(args []string, _, stderr io.Writer) int { return cmdIngest(args, stderr) },
	"eval":          cmdEval,
	"rules":         cmdRules,
	"policy":        func(args []string, stdout, stderr io.Writer) int { return cmdPolicy(args, os.Stdin, stdout, stderr) },
	"internal-exec": func(args []string, _, stderr io.Writer) int { return cmdInternalExec(args, stderr) },
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return exitUsage
	}
	switch args[0] {
	case "version":
		fmt.Fprintf(stdout, "tidysafe %s (commit %s, %s)\n", version, commit(), runtime.Version())
		return exitOK
	case "help", "-h", "--help":
		usage(stdout)
		return exitOK
	}
	if cmd, ok := commands[args[0]]; ok {
		return cmd(args[1:], stdout, stderr)
	}
	fmt.Fprintf(stderr, "tidysafe: unknown command %q\n", args[0])
	usage(stderr)
	return exitUsage
}

// commit is the commit this program was built from.
func commit() string {
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" {
				return s.Value
			}
		}
	}
	return "unknown"
}

func usage(w io.Writer) {
	fmt.Fprint(w, `usage: tidysafe COMMAND [ARGS]   (SPEC §17.2; --policy PATH defaults to `+defaultPolicy+`)

  daemon [--policy PATH]                 run the daemon (LaunchDaemon)
  doctor [--policy PATH]                 run the startup checks (as: sudo -u tidysafe tidysafe doctor)
  status [--json]                        state, mode, attention items
  stop | resume                          set / remove the kill switch (resume also leaves the halted state)
  reindex                                rebuild the index from the journal
  verify-log [--audit-dir DIR] [--from YYYY-MM] [--anchor SEQ:HASH ...] [--anchors-file PATH]
                                         journal from the policy's state_dir unless --audit-dir
  secrets set pc-token NAME | list | remove pc-token NAME
                                         the tokens of the paired PCs (as: sudo -u tidysafe)
  llm-check [--policy PATH] [--provider P] [--endpoint URL] [--model NAME] [--file TEXT]
                                         development helper; categories and LLM settings from
                                         --policy, else from the example policy
  version

  rules check [FILE]                     validate rules.yaml (default: rules_repo/rules.yaml)
  rules get | rules put                  read / save rules.yaml as JSON (used by the PC app)
  policy get | check | put               read / check / save policy.yaml as JSON (used by the PC app)
  policy value [--policy PATH] KEY       one setting, e.g. paths.inbox (used by install.sh)
  run --once [--dry-run]                 scan the inbox now
  retry <file_id>                        unblock a file blocked after repeated errors
  undo <seq|file_id>                     move an archived file back to review
  index-archive [--limit N] [--rekey]    hash the files already in the archive and learn from them
  ingest                                 bring uploads from iCloud into the inbox (LaunchAgent of the admin user)
  eval --testset DIR [--model NAME] [--thinking on|off] [--rules FILE] [--list]
                                         measure rules and language model on labeled documents
`)
}
