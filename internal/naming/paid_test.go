package naming

import (
	"errors"
	"testing"

	"github.com/phsc84/tidysafe/internal/dates"
)

func TestParsePaid(t *testing.T) {
	methods := map[string]string{"Hausbank": "bank", "Kreditkarte-Anna": "card", "Müller-Bank": "bank"}
	day := dates.Date{Y: 2026, M: 11, D: 20}
	for in, want := range map[string]Paid{
		"Muster & Co_2026-11-20_Hausbank":                {"Muster & Co", day, "Hausbank"},
		"Muster_2026-11-20_kreditkarte-anna":             {"Muster", day, "Kreditkarte-Anna"},
		"Muster_2026-11-20_2-Rechnung_Hausbank_Garantie": {"Muster", day, "Hausbank"},
		"Muster_2026-11-20_Müller-Bank":                 {"Muster", day, "Müller-Bank"},
		"Muster_2026-11-20_Hausbank_Kreditkarte-Anna":    {"Muster", day, ""}, // which one?
		"Muster_2026-11-20_Twint":                        {"Muster", day, ""},
		"Muster_2026-11-20":                              {"Muster", day, ""},
		"Muster_Nord_2026-11-20_Hausbank":                {"Muster_Nord", day, "Hausbank"},
	} {
		if got, ok := ParsePaid(in, methods); !ok || got != want {
			t.Errorf("%q: %+v %v", in, got, ok)
		}
	}
	for _, in := range []string{"Muster_2026-13-20_Hausbank", "2026-11-20_Hausbank", "Muster_2026-11", "Muster 2026-11-20 Hausbank", "a/b_2026-11-20", ""} {
		if got, ok := ParsePaid(in, methods); ok {
			t.Errorf("%q parses: %+v", in, got)
		}
	}
}

func TestTargetPaid(t *testing.T) {
	p := Params{DirTemplate: "Rechnungen/{year}", NameTemplate: "{sender}_{date}_{payment}", Issuer: "Muster & Co. AG", Date: dates.Date{Y: 2026, M: 11, D: 20}, Ext: "pdf"}
	if _, _, err := Target(p); !errors.Is(err, ErrNoPayment) {
		t.Errorf("without a method: %v", err)
	}
	p.Payment, p.Suffix = "Hausbank", "_2"
	if dir, name, err := Target(p); err != nil || dir != "Rechnungen/2026" || name != "Muster & Co. AG_2026-11-20_Hausbank_2.pdf" {
		t.Errorf("%s/%s %v", dir, name, err)
	}
	p.Issuer = "../x"
	if _, name, err := Target(p); err == nil {
		t.Errorf("unsafe sender: %s", name)
	}
}
