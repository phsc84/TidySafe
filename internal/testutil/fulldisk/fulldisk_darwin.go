// Package fulldisk lets writing fail in the middle of a file, as on a full disk.
package fulldisk

import (
	"os/signal"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// At makes the kernel refuse, for the whole test process, to write files beyond size bytes: the part
// before it is written, the rest is an error. free ends that; the end of the test does so, too.
func At(t *testing.T, size uint64) (free func()) {
	t.Helper()
	signal.Ignore(unix.SIGXFSZ) // else the process ends
	free = limit(t, size)
	t.Cleanup(func() { free(); signal.Reset(unix.SIGXFSZ) })
	return free
}

// Crash is At for a child process: writing beyond size bytes ends it on the spot, before any code of it
// can tidy up (seldom, the signal comes a moment later). For that, it gets the action of the system back,
// which Go has replaced.
func Crash(t *testing.T, size uint64) {
	t.Helper()
	var systems struct { // struct __sigaction: 0 is SIG_DFL
		handler, tramp uintptr
		mask           uint32
		flags          int32
	}
	if _, _, e := syscall.RawSyscall(syscall.SYS_SIGACTION, uintptr(unix.SIGXFSZ), uintptr(unsafe.Pointer(&systems)), 0); e != 0 {
		t.Fatal(e)
	}
	limit(t, size)
}

func limit(t *testing.T, size uint64) (free func()) {
	t.Helper()
	var was unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_FSIZE, &was); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setrlimit(unix.RLIMIT_FSIZE, &unix.Rlimit{Cur: size, Max: was.Max}); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := unix.Setrlimit(unix.RLIMIT_FSIZE, &was); err != nil {
			t.Error(err)
		}
	}
}
