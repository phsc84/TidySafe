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
		"Muster & Co_2026-11-20_Hausbank":                {"Muster & Co", day, "Hausbank", ""},
		"Muster_2026-11-20_kreditkarte-anna":             {"Muster", day, "Kreditkarte-Anna", ""},
		"Muster_2026-11-20_2-Rechnung_Hausbank_Garantie": {"Muster", day, "Hausbank", "2-Rechnung_Garantie"},
		"Muster_2026-11-20_Hausbank_bezahlt-CHF-99.00":   {"Muster", day, "Hausbank", "bezahlt-CHF-99.00"},
		"Muster_2026-11-20_Hausbank_2":                   {"Muster", day, "Hausbank", ""}, // TidySafe's own suffix
		"Muster_2026-11-20_Hausbank_Polo_12":             {"Muster", day, "Hausbank", "Polo"},
		"Muster_2026-11-20_Müller-Bank":                 {"Muster", day, "Müller-Bank", ""},
		"Muster_2026-11-20_Hausbank_Kreditkarte-Anna":    {"Muster", day, "", ""}, // which one?
		"Muster_2026-11-20_Twint":                        {"Muster", day, "", "Twint"},
		"Muster_2026-11-20":                              {"Muster", day, "", ""},
		"Muster_Nord_2026-11-20_Hausbank":                {"Muster_Nord", day, "Hausbank", ""},
		"L'Exemple_2026-11-20_Hausbank":                  {"L'Exemple", day, "Hausbank", ""}, // C268
		"M+W-Muster_2026-11-20_Hausbank":                 {"M+W-Muster", day, "Hausbank", ""},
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
	p.Note = "bezahlt-CHF-99.00"
	if _, name, err := Target(p); err != nil || name != "Muster & Co. AG_2026-11-20_Hausbank_bezahlt-CHF-99.00_2.pdf" {
		t.Errorf("with a note: %s %v", name, err)
	}
	p.Issuer, p.Note, p.Suffix = "L'Exemple M+W", "", ""
	if _, name, err := Target(p); err != nil || name != "L'Exemple M+W_2026-11-20_Hausbank.pdf" {
		t.Errorf("apostrophe and plus: %s %v", name, err)
	}
	p.Issuer = "../x"
	if _, name, err := Target(p); err == nil {
		t.Errorf("unsafe sender: %s", name)
	}
}
