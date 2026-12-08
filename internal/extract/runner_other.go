//go:build !unix

package extract

import (
	"context"
	"time"
)

func runProcess(context.Context, string, []string, []string, time.Duration, int) (Result, error) {
	return Result{}, ErrUnsupported
}

// ExecWithLimits is not available outside unix (D7).
func ExecWithLimits(int, int64, int, string, []string) error { return ErrUnsupported }
