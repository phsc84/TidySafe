package pcapp

import (
	"io"
	"os"
	"sync"
)

// LogMaxBytes is the size at which app.log is rotated; app.log.1 is the one older file
// (1 MiB × 2, §20.3). The log holds states and causes, never secrets or document data.
const LogMaxBytes = 1 << 20

// RotatingLog is an io.Writer for app.log. Write errors are ignored: logging never stops the app.
type RotatingLog struct {
	mu   sync.Mutex
	path string
	max  int64
	f    *os.File
	size int64
}

// NewRotatingLog writes to path, rotating at max bytes (0: LogMaxBytes).
func NewRotatingLog(path string, max int64) *RotatingLog {
	if max <= 0 {
		max = LogMaxBytes
	}
	return &RotatingLog{path: path, max: max}
}

func (l *RotatingLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil && l.size+int64(len(p)) > l.max {
		l.f.Close()
		l.f = nil
		os.Remove(l.path + ".1")
		os.Rename(l.path, l.path+".1")
	}
	if l.f == nil {
		f, err := os.OpenFile(l.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
		if err != nil {
			return len(p), nil
		}
		fi, err := f.Stat()
		if err != nil {
			f.Close()
			return len(p), nil
		}
		l.f, l.size = f, fi.Size()
	}
	n, _ := l.f.Write(p)
	l.size += int64(n)
	return len(p), nil
}

// Close closes the current file.
func (l *RotatingLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}

var _ io.WriteCloser = (*RotatingLog)(nil)
