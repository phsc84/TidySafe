//go:build !unix

package pipeline

import "errors"

var errAccessUnsupported = errors.New("access checks are only supported on macOS (D7)")

// notWritable and executable fail closed outside unix; TidySafe runs on macOS only (D7).
func notWritable(string) error { return errAccessUnsupported }
func executable(string) error  { return errAccessUnsupported }

// writable is checked on macOS only (D7).
func writable(string) error { return nil }
