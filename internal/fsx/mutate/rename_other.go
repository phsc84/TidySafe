//go:build !darwin

package mutate

// RenameNoReplace is not available outside macOS (D7). There is deliberately no fallback:
// a check-then-rename emulation would not be atomic and could overwrite a document (I2).
func RenameNoReplace(string, string) error { return ErrUnsupported }

// SyncDir is not available outside macOS (D7).
func SyncDir(string) error { return ErrUnsupported }
