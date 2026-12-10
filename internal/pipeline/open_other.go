//go:build !unix

package pipeline

import "os"

// openNoFollow: without O_NOFOLLOW outside unix (development only, D7); the scan already skipped
// symlinks by Lstat.
func openNoFollow(path string) (*os.File, error) { return os.Open(path) }
