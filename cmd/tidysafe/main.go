// Command tidysafe is the TidySafe (docs/SPEC.md).
//
// Implemented so far: version, verify-log, llm-check. The remaining commands of SPEC §17.2
// are added with their milestones.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/llm"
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

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return exitUsage
	}
	switch args[0] {
	case "version":
		commit := "unknown"
		if bi, ok := debug.ReadBuildInfo(); ok {
			for _, s := range bi.Settings {
				if s.Key == "vcs.revision" {
					commit = s.Value
				}
			}
		}
		fmt.Fprintf(stdout, "tidysafe %s (commit %s, %s)\n", version, commit, runtime.Version())
		return exitOK
	case "verify-log":
		return cmdVerifyLog(args[1:], stdout, stderr)
	case "llm-check":
		return cmdLLMCheck(args[1:], stdout, stderr)
	case "secrets":
		return cmdSecrets(args[1:], os.Stdin, stdout, stderr)
	case "daemon":
		return cmdDaemon(args[1:], stderr)
	case "doctor":
		return cmdDoctor(args[1:], stdout, stderr)
	case "status":
		return cmdStatus(args[1:], stdout, stderr)
	case "stop":
		return cmdStop(args[1:], stdout, stderr, clock.System{})
	case "resume":
		return cmdResume(args[1:], stdout, stderr)
	case "reindex":
		return cmdReindex(args[1:], stdout, stderr)
	case "run", "undo", "retry", "index-archive", "eval", "ingest":
		return cmdLater(args[0], args[1:], stderr)
	case "rules":
		return cmdRules(args[1:], stderr)
	case "internal-exec":
		return cmdInternalExec(args[1:], stderr)
	case "help", "-h", "--help":
		usage(stdout)
		return exitOK
	default:
		fmt.Fprintf(stderr, "tidysafe: unknown command %q\n", args[0])
		usage(stderr)
		return exitUsage
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `usage: tidysafe COMMAND [ARGS]   (SPEC §17.2; --policy PATH defaults to `+defaultPolicy+`)

  daemon [--policy PATH]                 run the daemon (LaunchDaemon)
  doctor [--policy PATH]                 run the startup checks (as: sudo -u tidysafe tidysafe doctor)
  status [--json]                        state, mode, attention items
  stop | resume                          set / remove the kill switch (resume also leaves the halted state)
  reindex                                rebuild the index from the journal
  verify-log [--audit-dir DIR] [--from YYYY-MM] [--anchor SEQ:HASH ...] [--anchors-file PATH]
  secrets set ui-password | api-token
  llm-check [--provider P] [--endpoint URL] --model NAME [--file TEXT]   development helper
  version

  not yet implemented: run --once [--dry-run] (M1), rules check [FILE] (M1), undo <seq|file_id> (M2),
  retry <file_id> (M2), index-archive [--limit N] [--rekey] (M2), ingest (M2), eval --testset DIR … (M4)
`)
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(s string) error { *m = append(*m, s); return nil }

// cmdVerifyLog verifies the journal. Until the config loader exists (M0), the audit directory is
// passed directly; later it is derived from paths.state_dir.
func cmdVerifyLog(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("verify-log", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("audit-dir", "", "journal directory (state_dir/audit)")
	from := fs.String("from", "", "first month to verify (YYYY-MM)")
	anchorsFile := fs.String("anchors-file", "", "anchors.log copied from the PC")
	var anchorArgs multiFlag
	fs.Var(&anchorArgs, "anchor", "anchor SEQ:HASH (repeatable)")
	if err := fs.Parse(args); err != nil || *dir == "" {
		fmt.Fprintln(stderr, "tidysafe verify-log: --audit-dir is required")
		return exitUsage
	}
	var anchors []journal.Anchor
	for _, a := range anchorArgs {
		an, err := journal.ParseAnchor(a)
		if err != nil {
			fmt.Fprintf(stderr, "tidysafe verify-log: %v\n", err)
			return exitUsage
		}
		anchors = append(anchors, an)
	}
	if *anchorsFile != "" {
		f, err := os.Open(*anchorsFile)
		if err != nil {
			fmt.Fprintf(stderr, "tidysafe verify-log: %v\n", err)
			return exitError
		}
		as, err := journal.ParseAnchorsFile(f)
		f.Close()
		if err != nil {
			fmt.Fprintf(stderr, "tidysafe verify-log: %v\n", err)
			return exitUsage
		}
		anchors = append(anchors, as...)
	}
	res, err := journal.Verify(*dir, *from, anchors)
	if err != nil {
		var ve *journal.VerifyError
		if errors.As(err, &ve) {
			fmt.Fprintf(stderr, "tidysafe verify-log: FAILED: %v\n", err)
			return exitVerify
		}
		fmt.Fprintf(stderr, "tidysafe verify-log: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "OK: %d records in %d files (seq %d…%d), %d anchors checked\ntail: seq %d hash %s\n",
		res.Records, res.Files, res.FirstSeq, res.LastSeq, res.Anchors, res.LastSeq, res.LastHash)
	return exitOK
}

// cmdLLMCheck tests a model server on the Mac before the pipeline exists: it checks that the
// model is served, then classifies a text file (or a built-in synthetic sample).
func cmdLLMCheck(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("llm-check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	provider := fs.String("provider", llm.ProviderOllama, "ollama | openai_compat")
	endpoint := fs.String("endpoint", "http://127.0.0.1:11434", "model server base URL (loopback only)")
	model := fs.String("model", "", "model name as known to the server")
	think := fs.Bool("disable-thinking", true, "ollama: send think=false")
	numCtx := fs.Int("num-ctx", 8192, "context window")
	file := fs.String("file", "", "UTF-8 text file with document text (default: synthetic sample)")
	timeout := fs.Duration("timeout", 120*time.Second, "request timeout")
	if err := fs.Parse(args); err != nil || *model == "" {
		fmt.Fprintln(stderr, "tidysafe llm-check: --model is required")
		return exitUsage
	}
	p, err := llm.New(llm.Config{Provider: *provider, Endpoint: *endpoint, Model: *model, DisableThinking: *think, Timeout: *timeout})
	if err != nil {
		fmt.Fprintf(stderr, "tidysafe llm-check: %v\n", err)
		return exitUsage
	}
	ctx := context.Background()
	info, err := p.Info(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "tidysafe llm-check: %v\n", err)
		return exitError
	}
	digest := info.Digest
	if digest == "" {
		digest = "unknown"
	}
	fmt.Fprintf(stdout, "model: %s via %s (digest %s)\n", info.Model, info.Provider, digest)

	text := sampleText
	if *file != "" {
		b, err := os.ReadFile(*file)
		if err != nil {
			fmt.Fprintf(stderr, "tidysafe llm-check: %v\n", err)
			return exitError
		}
		text = string(b)
	}
	c := &llm.Classifier{Provider: p, Model: info, Seed: 42, NumCtx: *numCtx, MaxTokens: 512, MaxInputChars: 6000}
	res, err := c.Propose(ctx, llm.Input{Categories: exampleCategories, Today: time.Now().Format("2006-01-02"), Text: text})
	if err != nil {
		fmt.Fprintf(stderr, "tidysafe llm-check: %v (attempts %d)\n", err, res.Attempts)
		return exitError
	}
	o := res.Output
	amount := "null"
	if o.Amount != nil {
		amount = o.Amount.Value + " " + o.Amount.Currency
	}
	fmt.Fprintf(stdout, "category: %s\nissuer: %s\ndate: %s\ndoc_type: %s\namount: %s\nconfidence: %.3f\nprompt tokens: %d, attempts: %d, duration: %s\n",
		o.Category, o.Issuer, o.DocumentDate, o.DocType, amount, float64(o.ConfidencePM)/1000,
		res.PromptTokens, res.Attempts, res.Duration.Round(time.Millisecond))
	return exitOK
}

// exampleCategories mirrors configs/policy.example.yaml until the config loader exists.
var exampleCategories = []llm.Category{
	{ID: "steuern", Label: "Steuerdokument", Precedence: 10, Description: "Tax statements and all tax-relevant documents: tax returns, assessments, tax invoices, salary statements, bank tax statements, donation receipts, documents issued for tax purposes"},
	{ID: "versicherung", Label: "Versicherung", Precedence: 20, Description: "Insurance documents: policies, premium invoices, benefit statements, insurer correspondence"},
	{ID: "kreditauszug", Label: "Kreditauszug", Precedence: 30, Description: "Bank credit statements: loan and mortgage statements from banks (not credit card statements)"},
	{ID: "kontoauszug", Label: "Kontoauszug", Precedence: 40, Description: "Bank account statements"},
	{ID: "rechnung", Label: "Rechnung", Precedence: 90, Description: "Invoices and bills, including credit card statements, not covered by a more specific category"},
}

const sampleText = `Musterwerk Energie AG
Industriestrasse 1, 9490 Musterdorf
Rechnung Nr. 2026-11-4711
Rechnungsdatum: 03.11.2026
Stromlieferung Oktober 2026
Total zu bezahlen CHF 123.45
Zahlbar bis 03.12.2026`
