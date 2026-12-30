package ingest

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/fsx"
)

// Uploads that stay in the folder (§22.4.3, C223). The user sees on the PC that a file is still there, but
// nobody looks; so the daemon is told how many the agent does not take over.

// leftAfter: an upload that has not changed for so long and is still there is one the agent cannot take over.
const leftAfter = time.Hour

// leave remembers an entry that is never taken over: a folder, a symlink or a hard link.
func (a *Agent) leave(name string, info fsx.Info, now time.Time) {
	if f := a.files[name]; f == nil || !f.other {
		a.files[name] = &fileState{id: info.Identity, seen: now, reported: map[string]bool{}, other: true}
	}
}

// countLeft counts the uploads that are left and names in the log those without a reason in it. One that
// only waits for its turn is not left.
func (a *Agent) countLeft(ctx context.Context, now time.Time) {
	if a.needHello {
		return // the daemon refused or is away: nothing was found out
	}
	a.left = 0
	for _, name := range slices.Sorted(maps.Keys(a.files)) {
		f := a.files[name]
		if f.queued || now.Sub(f.seen) <= leftAfter {
			continue
		}
		a.left++
		switch {
		case f.other:
			a.deferred(ctx, name, f, control.IngestUnsupported)
		case f.attempts == 0 && !f.reported[control.IngestTooLarge] && !f.reported[control.IngestUnsupported]:
			a.deferred(ctx, name, f, control.IngestNotStable)
		}
	}
}
