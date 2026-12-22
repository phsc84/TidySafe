package ui

import (
	"net/url"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/config"
)

// The box "Only month and year" (§18.5, C133).
func TestFormDate(t *testing.T) {
	p := &config.Policy{}
	for _, c := range [][3]string{{"2026-09-30", "1", "2026-09"}, {"2026-09-30", "", "2026-09-30"}, {"", "1", ""}, {"x", "1", "x"}} {
		if got := formDate(p, "steuern", c[0], c[1]); got != c[2] {
			t.Errorf("%v: %s", c, got)
		}
	}
	if dayField("2026-02") != "2026-02-28" || dayField("2026-02-03") != "2026-02-03" || dayField("") != "" {
		t.Error("dayField")
	}
	if !monthOnly("2026-02") || monthOnly("2026-02-03") || monthOnly("") {
		t.Error("monthOnly")
	}
}

func TestConfirmMonth(t *testing.T) {
	u := newFileUI(t)
	confirm := "/documents/" + fileE + "/confirm"
	u.submit(confirm, url.Values{"version": {"31"}, "category": {"rechnung"}, "issuer": {"Muster"}, "date": {"2025-11-30"}, "month_only": {"1"}})
	if c := u.backend.calls[len(u.backend.calls)-1]; c.confirm.Date != "2025-11" {
		t.Errorf("%+v", c)
	}
	if b := u.page("/documents/" + fileE).Body.String(); !strings.Contains(b, `name="month_only"`) {
		t.Error("the box is missing")
	}
}
