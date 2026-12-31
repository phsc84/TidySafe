package view

import (
	"slices"
	"testing"
)

// The times to choose from hold the one in force, once and in order (C232).
func TestIntervals(t *testing.T) {
	for now, want := range map[int][]string{
		60:   {"Every 1 minute", "Every 2 hours"},
		0:    {"Always at once", "Every 1 minute", "Every 2 hours"},
		90:   {"Every 1 minute", "Every 90 seconds", "Every 2 hours"},
		7200: {"Every 1 minute", "Every 2 hours"},
		9000: {"Every 1 minute", "Every 2 hours", "Every 150 minutes"},
	} {
		var got []string
		for _, o := range intervals("Every ", now, 60, 7200) {
			got = append(got, o.Label)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%d: %q, want %q", now, got, want)
		}
	}
}
