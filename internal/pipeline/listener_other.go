//go:build !darwin

package pipeline

import "errors"

func listenerUID(int) (int, bool, error) { return 0, false, errors.New("macOS only") }
