package api

import (
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/pipeline"
)

func (f *fakeBackend) LookForUploads() bool {
	f.calls = append(f.calls, call{action: "look"})
	return !f.noUploads
}

// *Check for uploads* asks the agent for a look (C236).
func TestLookForUploads(t *testing.T) {
	u := newTestUI(t)
	if w := u.v1("POST", "/v1/uploads/look", struct{}{}); w.Code != 200 || len(u.backend.calls) != 1 {
		t.Errorf("%d %s %v", w.Code, w.Body, u.backend.calls)
	}
	u.backend.noUploads = true
	if w := u.v1("POST", "/v1/uploads/look", struct{}{}); w.Code != 409 || !strings.Contains(w.Body.String(), "switched off") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	u.backend.view.Halted = &pipeline.HaltState{Reason: "circuit_breaker"}
	if w := u.v1("POST", "/v1/uploads/look", struct{}{}); w.Code != 423 {
		t.Errorf("while stopped: %d %s", w.Code, w.Body)
	}
}
