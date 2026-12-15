//go:build unix

package ingest

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// The inbox copy gets the agent's own primary group, not the group of the inbox (§22.4.6).
func TestInboxCopyHasOwnGroup(t *testing.T) {
	r := newRig(t)
	// Like the real inbox (group tidysafe): another group of this user, so the copy would inherit it.
	groups, err := os.Getgroups()
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range groups {
		if g != os.Getgid() {
			if err := os.Chown(r.inbox, -1, g); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	r.upload("a.pdf", pdf)
	r.round()
	r.clk.Advance(61 * time.Second)
	r.round()
	fi, err := os.Stat(filepath.Join(r.inbox, "a.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	if gid := int(fi.Sys().(*syscall.Stat_t).Gid); gid != os.Getgid() {
		t.Errorf("group %d, want %d", gid, os.Getgid())
	}
}
