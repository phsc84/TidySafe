package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/pipeline"
)

// maxIndexTimeouts is how many calls in a row may time out: one document with many pages to OCR
// can keep the daemon busy for several minutes.
const maxIndexTimeouts = 20

// cmdIndexArchive: `tidysafe index-archive [--limit N] [--rekey]` (§17.2, §10.8). The daemon
// works in slices, so the inbox is served in between; the command asks for the next slice until
// the archive is done. Interrupting it is safe: the next run skips what is already indexed.
func cmdIndexArchive(args []string, stdout, stderr io.Writer) int {
	const use = "usage: tidysafe index-archive [--limit N] [--rekey] [--policy PATH]"
	fl, policy := newFlags("index-archive", stderr)
	limit := fl.Int("limit", 0, "hash at most N new files (0 = all)")
	rekey := fl.Bool("rekey", false, "recompute the IBAN sender keys")
	if err := fl.Parse(args); err != nil || fl.NArg() != 0 {
		fmt.Fprintln(stderr, use)
		return exitUsage
	}
	if *limit < 0 {
		fmt.Fprintln(stderr, "tidysafe index-archive: --limit must not be negative")
		fmt.Fprintln(stderr, use)
		return exitUsage
	}
	p, rc := loadPolicy(*policy, stderr, "index-archive")
	if rc != exitOK {
		return rc
	}
	var sum pipeline.IndexArchiveResult
	a := control.IndexArchiveArgs{Limit: *limit, Rekey: *rekey}
	timeouts := 0
	for {
		r, err := indexSliceCall(p.Control.Socket, a)
		var pe *control.Error
		if errors.As(err, &pe) && pe.Code == control.CodeTimeout && timeouts < maxIndexTimeouts {
			timeouts++ // the daemon finishes the file; asking again continues after it
			fmt.Fprintln(stderr, "still working on a large file ...")
			continue
		}
		if err != nil {
			if errors.Is(err, control.ErrUnreachable) {
				fmt.Fprintf(stderr, "tidysafe index-archive: the daemon is not reachable on %s\n", p.Control.Socket)
			} else {
				fmt.Fprintf(stderr, "tidysafe index-archive: %v\n", err)
			}
			printIndexed(stdout, sum, *rekey)
			return exitFor(err)
		}
		timeouts = 0
		addIndexed(&sum, r)
		limitHit := *limit > 0 && sum.Hashed >= *limit
		if r.Next == "" || limitHit {
			printIndexed(stdout, sum, *rekey)
			if r.Next != "" {
				fmt.Fprintln(stdout, "stopped at --limit; run the command again for the rest")
			}
			return exitOK
		}
		fmt.Fprintf(stderr, "%d files hashed, %d imported ...\n", sum.Hashed, sum.Imported)
		a.After = r.Next
		if *limit > 0 {
			a.Limit = *limit - sum.Hashed
		}
	}
}

func indexSliceCall(socket string, a control.IndexArchiveArgs) (pipeline.IndexArchiveResult, error) {
	var r pipeline.IndexArchiveResult
	ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
	defer cancel()
	raw, err := control.Call(ctx, socket, "index_archive", a)
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return r, fmt.Errorf("read answer: %w", err)
	}
	return r, nil
}

func addIndexed(sum *pipeline.IndexArchiveResult, r pipeline.IndexArchiveResult) {
	sum.Hashed += r.Hashed
	sum.DuplicatesFound += r.DuplicatesFound
	sum.Moved += r.Moved
	sum.Removed += r.Removed
	sum.Added += r.Added
	sum.Imported += r.Imported
	sum.Rekeyed += r.Rekeyed
	sum.Skipped += r.Skipped
	sum.Errors += r.Errors
}

func printIndexed(w io.Writer, r pipeline.IndexArchiveResult, rekey bool) {
	fmt.Fprintf(w, "archive: %d files hashed, %d added to the index (%d of them copies), %d imported as references, %d skipped, %d errors\n",
		r.Hashed, r.Added, r.DuplicatesFound, r.Imported, r.Skipped, r.Errors)
	if r.Moved+r.Removed > 0 {
		fmt.Fprintf(w, "changed by you: %d files moved or renamed, %d deleted or replaced\n", r.Moved, r.Removed)
	}
	if rekey {
		fmt.Fprintf(w, "sender keys recomputed: %d files changed\n", r.Rekeyed)
	}
}
