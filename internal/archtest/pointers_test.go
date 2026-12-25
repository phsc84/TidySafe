package archtest

import (
	"path/filepath"
	"testing"

	"github.com/phsc84/safekit/guitest"
)

// A Go pointer reaches Windows only through a call that keeps it alive and in place (C186).
func TestPointerArguments(t *testing.T) { guitest.PointerArguments(t, filepath.Join("..", "..")) }
