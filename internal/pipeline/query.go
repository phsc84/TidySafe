package pipeline

import (
	"database/sql"
	"errors"
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
)

// Reading the index in the worker. A read that fails says nothing about the document: "not known" and
// "cannot be read" must never look the same. So it halts the daemon like a failed write (I7), and
// nothing moves after it, whatever the caller makes of the empty value.

// row reads one row; found is false if there is none.
func (d *Daemon) row(q string, args []any, dest ...any) (found bool) {
	found, _ = d.find(q, args, dest...)
	return found
}

// find is row for a caller that has to answer someone: err says that the index could not be read.
func (d *Daemon) find(q string, args []any, dest ...any) (found bool, err error) {
	err = d.ix.DB().QueryRow(q, args...).Scan(dest...)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if !d.readOK(err) {
		return false, fmt.Errorf("pipeline: index: %w", err)
	}
	return true, nil
}

// one reads one value; without a row, or with NULL, it is the zero value.
func one[T any](d *Daemon, q string, args ...any) T {
	var v sql.Null[T]
	d.row(q, args, &v)
	return v.V
}

// rows calls fn for every row. fn must not use the index: the worker has one connection.
func (d *Daemon) rows(q string, args []any, fn func(scan func(...any) error) error) error {
	rows, err := d.ix.DB().Query(q, args...)
	if err == nil {
		for err == nil && rows.Next() {
			err = fn(rows.Scan)
		}
		err = errors.Join(err, rows.Err(), rows.Close())
	}
	if !d.readOK(err) {
		return fmt.Errorf("pipeline: index: %w", err)
	}
	return nil
}

// readOK halts for an error of a read. While the daemon stops, the index may be closed already.
func (d *Daemon) readOK(err error) bool {
	if err == nil {
		return true
	}
	d.log.Error("index read failed", "error", err.Error())
	if d.ctx == nil || d.ctx.Err() == nil {
		d.indexBroken = true
		d.halt(HaltIndexFailure, "read")
	}
	return false
}

// panicked records a panic of the worker: where it happened, never a text of a document (§22.2). A move
// that was under way halts. It must be called with the result of recover().
func (d *Daemon) panicked(what string, r any) {
	reason := fmt.Sprintf("%T", r)
	if e, ok := r.(runtime.Error); ok {
		reason = e.Error()
	}
	var at []string
	for line := range strings.Lines(string(debug.Stack())) { // the lines with a file name
		if line = strings.TrimSpace(line); strings.Contains(line, ".go:") && !strings.Contains(line, "/runtime/") && len(at) < 8 {
			line, _, _ = strings.Cut(line, " +0x")
			at = append(at, line[strings.LastIndex(line, "/")+1:])
		}
	}
	d.log.Error("panic", "in", what, "reason", reason, "at", strings.Join(at, " < "))
	if d.run != nil {
		d.checkMove()
	}
}

// guarded runs a step of the worker that belongs to no document. After a panic its state is not known, so
// the daemon halts instead of starting over and over.
func (d *Daemon) guarded(what string, fn func()) {
	defer func() {
		if r := recover(); r != nil {
			d.panicked(what, r)
			d.halt(HaltInternalError, what)
		}
	}()
	fn()
}

// checkMove halts if an intent has no result: then it is not certain where the document is (I7). The
// recovery looks at it at the next start or resume (§12.5).
func (d *Daemon) checkMove() {
	if seq := d.run.exec.Unfinished(); seq != 0 {
		d.halt(HaltMoveUnfinished, fmt.Sprintf("intent seq %d", seq))
	}
}
