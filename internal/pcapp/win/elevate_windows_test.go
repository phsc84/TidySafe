package win

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The error of the elevated step reaches setup as its exit code; here without the question of Windows (§20.3, C138).
func TestRunWait(t *testing.T) {
	if n := unsafe.Sizeof(shellExecuteInfo{}); n != 112 {
		t.Fatalf("SHELLEXECUTEINFOW has %d bytes, want 112", n)
	}
	cmd := filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	if err := runWait("open", cmd, "/c", "exit", "0"); err != nil {
		t.Errorf("exit 0: %v", err)
	}
	denied := ExitCode(fmt.Errorf("copy: %w", &os.PathError{Op: "open", Path: "x", Err: windows.ERROR_ACCESS_DENIED}))
	if err := runWait("open", cmd, "/c", "exit", fmt.Sprint(denied)); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Errorf("access denied: %v", err)
	}
	if err := runWait("open", filepath.Join(t.TempDir(), "none.exe")); !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		t.Errorf("no such program: %v", err)
	}
	if ExitCode(nil) != 0 || ExitCode(errors.New("other")) == 0 {
		t.Error("exit codes")
	}
	if dir, err := ProgramDir(); err != nil || !strings.HasSuffix(dir, `\TidySafe`) || !filepath.IsAbs(dir) {
		t.Errorf("%q %v", dir, err)
	}
}
