//go:build faultinject

package journal

import "os"

// crashMidWrite simulates a crash while a record is written (TIDYSAFE_CRASH_AT=mid_journal_write,
// §23.1): half the line reaches the file, then the process exits with 99.
func crashMidWrite(f *os.File, line []byte) {
	if os.Getenv("TIDYSAFE_CRASH_AT") == "mid_journal_write" {
		f.Write(line[:len(line)/2])
		f.Sync()
		os.Exit(99)
	}
}
