package api

import (
	"testing"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/wire"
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
	u.v1("POST", "/v1/documents/"+fileE+"/confirm", wire.ConfirmRequest{Version: 31, Values: wire.Values{Category: "rechnung", Sender: "Muster", Date: "2025-11-30", MonthOnly: true}})
	if c := u.backend.calls[len(u.backend.calls)-1]; c.confirm.Date != "2025-11" {
		t.Errorf("%+v", c)
	}
}
