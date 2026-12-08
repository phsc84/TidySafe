package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// Operational log (§22.2): state/log/tidysafe.log, rotated at 10 MiB, five files in all
// (tidysafe.log and tidysafe.log.1 … .4). It holds codes and file_ids, never document content.
const (
	logFileName  = "tidysafe.log"
	logMaxBytes  = 10 << 20
	logKeepFiles = 5
)

// rotatingLog is an io.Writer for slog. If the log file cannot be opened or written, it writes to
// fallback (stderr; launchd keeps it in log/launchd.err): logging never stops the daemon.
type rotatingLog struct {
	mu       sync.Mutex
	dir      string
	maxBytes int64
	keep     int
	fallback io.Writer
	f        *os.File
	size     int64
	warned   bool
}

func newRotatingLog(dir string, fallback io.Writer) *rotatingLog {
	return &rotatingLog{dir: dir, maxBytes: logMaxBytes, keep: logKeepFiles, fallback: fallback}
}

func (l *rotatingLog) path(n int) string {
	p := filepath.Join(l.dir, logFileName)
	if n > 0 {
		p += fmt.Sprintf(".%d", n)
	}
	return p
}

// open opens the current file for appending. The log directory is created only below an
// existing state_dir (S2: the daemon never creates state_dir itself).
func (l *rotatingLog) open() error {
	if _, err := os.Stat(filepath.Dir(l.dir)); err != nil {
		return err
	}
	if err := os.MkdirAll(l.dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(l.path(0), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	l.f, l.size = f, fi.Size()
	return nil
}

// rotate shifts tidysafe.log.N to .N+1 (the oldest is replaced) and starts a new file.
func (l *rotatingLog) rotate() error {
	if l.f != nil {
		l.f.Close()
		l.f = nil
	}
	for n := l.keep - 2; n >= 0; n-- {
		err := os.Rename(l.path(n), l.path(n+1))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return l.open()
}

func (l *rotatingLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		if err := l.open(); err != nil {
			return l.fail(p, err)
		}
	}
	if l.size > 0 && l.size+int64(len(p)) > l.maxBytes {
		if err := l.rotate(); err != nil {
			return l.fail(p, err)
		}
	}
	n, err := l.f.Write(p)
	l.size += int64(n)
	if err != nil {
		l.f.Close()
		l.f = nil
		return l.fail(p, err)
	}
	return n, nil
}

// fail writes to the fallback; the first failure is reported there once.
func (l *rotatingLog) fail(p []byte, err error) (int, error) {
	if !l.warned {
		fmt.Fprintf(l.fallback, "tidysafe: log file %s unavailable, logging to stderr: %v\n", l.path(0), err)
		l.warned = true
	}
	return l.fallback.Write(p)
}

// Close closes the current file.
func (l *rotatingLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}
