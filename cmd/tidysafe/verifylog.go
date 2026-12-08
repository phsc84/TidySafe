package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/journal"
)

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(s string) error { *m = append(*m, s); return nil }

// cmdVerifyLog verifies the whole journal (§15.4): chain, seq continuity, hashes, strict parsing
// and optional anchors. The journal is state_dir/audit from the policy; --audit-dir overrides it
// (tests, copies of a journal).
func cmdVerifyLog(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("verify-log", flag.ContinueOnError)
	fs.SetOutput(stderr)
	policy := fs.String("policy", defaultPolicy, "policy file (journal: state_dir/audit)")
	dir := fs.String("audit-dir", "", "journal directory; overrides the policy")
	from := fs.String("from", "", "first month to verify (YYYY-MM)")
	anchorsFile := fs.String("anchors-file", "", "anchors.log copied from the PC")
	var anchorArgs multiFlag
	fs.Var(&anchorArgs, "anchor", "anchor SEQ:HASH (repeatable)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: tidysafe verify-log [--policy PATH | --audit-dir DIR] [--from YYYY-MM] [--anchor SEQ:HASH ...] [--anchors-file PATH]")
		return exitUsage
	}
	if *dir == "" {
		l, err := config.Load(*policy)
		if err != nil {
			fmt.Fprintf(stderr, "tidysafe verify-log: %v\n", err)
			return exitError
		}
		*dir = filepath.Join(l.Policy.Paths.StateDir, "audit")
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
