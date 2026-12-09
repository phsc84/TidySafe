//go:build faultinject

package executor

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/journal"
)

// The crash points of §23.1: the child process moves one file live and exits with 99 at the
// chosen point; the parent reopens the journal (torn-tail repair), runs recovery and checks
// where the file is and what the journal says.

// runCrashChild runs in the child: same installation, crash point from TIDYSAFE_CRASH_POINT.
func runCrashChild(dir string) int {
	e := setupEnv(&testing.T{}, dir)
	p := filepath.Join(e.roots[RootInbox], "scan.pdf")
	info, err := fsx.Lstat(p)
	if err != nil {
		return 3
	}
	fid, _ := FileSHA256(p)
	os.Setenv("TIDYSAFE_CRASH_AT", os.Getenv("TIDYSAFE_CRASH_POINT")) // only now: setup must not crash
	e.x.Move(fileReq(Loc{Root: RootInbox, Path: "scan.pdf"}, info.Identity, fid, "live"))
	return 0 // reached only if the crash point did not fire
}

func TestCrashPoints(t *testing.T) {
	requireDarwin(t)
	tests := []struct {
		point           string
		pending         int    // intents without result after reopening
		status          string // recovery status
		fileInArchive   bool
		journalRepaired bool
	}{
		{"after_intent", 1, StatusRecoveredNotMoved, false, false},
		{"after_rename", 1, StatusRecoveredOK, true, false},
		{"before_result", 1, StatusRecoveredOK, true, false},
		{"mid_journal_write", 0, "", false, true},
	}
	for _, tc := range tests {
		t.Run(tc.point, func(t *testing.T) {
			dir, _ := filepath.EvalSymlinks(t.TempDir())
			e := setupEnv(t, dir)
			e.put(RootInbox, "scan.pdf", "%PDF-1.4 crash test")
			os.MkdirAll(filepath.Join(e.roots[RootArchive], "Rechnungen", "2026"), 0o750) // first write = the intent
			e.j.Close()

			cmd := exec.Command(os.Args[0], "-test.run=^$")
			cmd.Env = append(os.Environ(), "TIDYSAFE_CRASH_CHILD="+dir, "TIDYSAFE_CRASH_POINT="+tc.point)
			out, err := cmd.CombinedOutput()
			if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 99 {
				t.Fatalf("child did not crash at %s: %v\n%s", tc.point, err, out)
			}

			j, repair, err := journal.Open(e.audit, e.clk) // torn-tail repair (§15.4)
			if err != nil {
				t.Fatal(err)
			}
			e.j = j
			e.x.Append = j.Append
			if (repair != nil) != tc.journalRepaired {
				t.Errorf("journal repaired = %v, want %v", repair != nil, tc.journalRepaired)
			}
			pending, err := PendingIntents(e.events())
			if err != nil || len(pending) != tc.pending {
				t.Fatalf("pending = %d (%v), want %d", len(pending), err, tc.pending)
			}
			res, err := e.x.Recover(pending)
			if err != nil {
				t.Fatalf("recover: %v", err)
			}
			if tc.pending == 1 && res[0].Status != tc.status {
				t.Errorf("status = %s, want %s", res[0].Status, tc.status)
			}
			inArchive := exists(filepath.Join(e.roots[RootArchive], "Rechnungen", "2026", "2026-11-03_Muster_Rechnung.pdf"))
			inInbox := exists(filepath.Join(e.roots[RootInbox], "scan.pdf"))
			if inArchive != tc.fileInArchive || inInbox == tc.fileInArchive {
				t.Errorf("file in archive %v, in inbox %v", inArchive, inInbox)
			}
			if _, err := journal.Verify(e.audit, "", nil); err != nil {
				t.Errorf("journal does not verify after recovery: %v", err)
			}
			if p, _ := PendingIntents(e.events()); len(p) != 0 {
				t.Errorf("%d intents still pending", len(p))
			}
			if strings.Contains(string(out), "panic") {
				t.Errorf("child panicked:\n%s", out)
			}
		})
	}
}
