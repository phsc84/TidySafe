package ui

import (
	"strings"
	"testing"
)

// The version in the navigation is a date; the commit is in its tooltip (C134).
func TestVersionShown(t *testing.T) {
	u := newReviewUI(t)
	u.Server.version = "20261222T2023Z.d3f2b90"
	b := u.page("/").Body.String()
	if !strings.Contains(b, `title="Version of TidySafe: 2026-12-22 21:23 (d3f2b90)">2026-12-22 21:23</span>`) {
		t.Error("the version is not a date")
	}
}
