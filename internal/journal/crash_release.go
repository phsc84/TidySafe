//go:build !faultinject

package journal

import "os"

// crashMidWrite is a no-op outside fault-injection builds.
func crashMidWrite(*os.File, []byte) {}
