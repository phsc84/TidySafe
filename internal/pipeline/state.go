package pipeline

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

// HaltFile is the persistent halted state below state_dir (§6.3, §12.6, I9).
const HaltFile = "halt.json"

// Halt reasons (§12.6).
const (
	HaltCircuitBreaker   = "circuit_breaker"
	HaltJournalFailure   = "journal_failure"
	HaltIndexFailure     = "index_failure"
	HaltRecoveryConflict = "recovery_conflict"
	HaltRecoveryMissing  = "recovery_missing"
	HaltRecoveryFailed   = "recovery_failed" // the unfinished moves could not be examined
	HaltMoveUnfinished   = "move_unfinished" // an error or a panic between the intent and the result of a move
	HaltInternalError    = "internal_error"  // a panic outside of a document
	HaltChainMismatch    = "chain_mismatch"
	HaltConfigTamper     = "config_tamper"
)

// HaltState is the content of halt.json.
type HaltState struct {
	Reason string `json:"reason"`
	Since  string `json:"since"`
	Detail string `json:"detail"`
	Seq    int64  `json:"seq"` // seq of the halted event; 0 if the journal could not be written
}

// readHalt returns the halted state, or nil if halt.json does not exist.
func readHalt(stateDir string) (*HaltState, error) {
	b, err := os.ReadFile(filepath.Join(stateDir, HaltFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("pipeline: %w", err)
	}
	var h HaltState
	if err := json.Unmarshal(b, &h); err != nil || h.Reason == "" {
		// An unreadable halt file still means halted: never resume implicitly (I9).
		return &HaltState{Reason: "unknown", Detail: "halt.json unreadable"}, nil
	}
	return &h, nil
}

func writeHalt(stateDir string, h HaltState) error {
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(stateDir, HaltFile), append(b, '\n'))
}

func removeHalt(stateDir string) error {
	err := os.Remove(filepath.Join(stateDir, HaltFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("pipeline: %w", err)
	}
	return syncDir(stateDir)
}

// killSwitchPresent reports whether the kill-switch file exists (I10). The daemon only looks at
// it; it never creates or removes it. Any entry counts, and so does an error other than
// "does not exist" (fail closed).
func killSwitchPresent(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// writeAtomic writes a state file: temp file (0600) in the same directory, fsync, rename,
// directory fsync. Only used inside state_dir (I1 e).
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("pipeline: %w", err)
	}
	name := f.Name()
	_, werr := f.Write(data)
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(name, path)
	}
	if werr != nil {
		os.Remove(name)
		return fmt.Errorf("pipeline: write %s: %w", filepath.Base(path), werr)
	}
	return syncDir(dir)
}

func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil // directories cannot be fsynced there; TidySafe runs on macOS (D7)
	}
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("pipeline: %w", err)
	}
	defer d.Close()
	return d.Sync()
}

// cleanTmp empties state_dir/tmp at start (§8.1). tmp holds only TidySafe's own working copies.
func cleanTmp(stateDir string) error {
	tmp := filepath.Join(stateDir, "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return fmt.Errorf("pipeline: %w", err)
	}
	entries, err := os.ReadDir(tmp)
	if err != nil {
		return fmt.Errorf("pipeline: %w", err)
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(tmp, e.Name())); err != nil {
			return fmt.Errorf("pipeline: clean tmp: %w", err)
		}
	}
	return nil
}
