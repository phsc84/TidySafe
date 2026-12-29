package naming

import (
	"testing"

	"github.com/phsc84/tidysafe/internal/dates"
)

// A period in a learned name belongs to the document it was learned from (C205).
func TestFreeDatePeriods(t *testing.T) {
	for _, s := range []string{
		"Lohnausweis_2025", "{date}_Jahresabrechnung_2025", "Nebenkosten 2025-2026", "Schuljahr {year}-27", "Schuljahr {year}_27",
		"Rechnung 15.01.{year}", "Rechnung 1.{year}", "Rechnung 15. 1. {year}", "Rechnung 15.01.26", "{date}_bis_31.12.",
		"{year}_01", "01_{year}", "31_12_{year}", "20260115_Strom", "202601_Strom", "15012026", "Strom_012026",
		"Strom Januar {year}", "Strom Januar", "Oktoberabrechnung", "Miete März", "Miete Ma\u0308rz", "Miete Mai", "Strom Okt {year}", "{year}_Jan-Mar", "Sept. {year}",
		"Q1 {year}", "Strom_Q3", "3Q {year}", "1. Quartal {year}", "Quartal 3", "II. Semester", "Zweites Halbjahr", "H1 {year}", "{year} HJ2", "KW 12",
	} {
		if got := FreeDate(s); got != "" {
			t.Errorf("FreeDate(%q) = %q, want none", s, got)
		}
	}
	for _, s := range []string{
		"{date}_{issuer}_{label}", "{year}-{month}_Kontoauszug", "Strom {year}", "{year}_Steuerausweis{account?}", "{sender}_{date}_{payment}",
		"{date}_Konto 1234", "{date}_Säule 3a", "{date}_Haus 2", "Haus 2 {year}", "{date}_Vertrag-Nr. 20261", "{date}_Jan_Muster", "{date}_Quartalsabrechnung",
		"{date}_Maier", "{date}_Marchand", "{date}_Semesterbeitrag", "{date}_H1", "{date}_1234567890", "{date}_Version 1.2",
	} {
		if got := FreeDate(s); got != s {
			t.Errorf("FreeDate(%q) = %q, want it unchanged", s, got)
		}
	}
}

// A folder for a month or a quarter is not the folder of the sender's next document (C205).
func TestDirPatternMonths(t *testing.T) {
	d := dates.Date{Y: 2026, M: 10, D: 1}
	for in, want := range map[string]string{
		"Strom/2026/10":              "Strom/{year}/{month}",
		"Strom/2026/09":              "Strom/{year}/{month}",
		"Strom/2025/12":              "Strom/{year}/{month}",
		"Strom/2026-10":              "Strom/{year}-{month}",
		"Strom/2026-10 Haus":         "Strom/{year}-{month} Haus",
		"Strom/10-2026":              "Strom/{month}-{year}",
		"Strom/2026/Oktober":         "Strom/{year}",
		"Strom/2026/10 Oktober/Haus": "Strom/{year}",
		"Strom/2026/Okt":             "Strom/{year}",
		"Strom/Oktober 2026":         "Strom",
		"Strom/Oktober":              "Strom",
		"Strom/2026/Q3":              "Strom/{year}",
		"Strom/3. Quartal 2026":      "Strom",
		"Oktober 2026":               "",
		"Familie/2026/Jan":           "Familie/{year}/Jan", // a person
		"Familie/August":             "Familie/August",
		"Strom/2026/10 Haus":         "Strom/{year}/10 Haus",
		"Strom/2026/13":              "Strom/{year}/13",
		"Haus 10/2026":               "Haus 10/{year}",
		"Audi Q3/2026":               "Audi Q3/{year}",
		"Alt/2019/10":                "Alt/2019/10",
	} {
		got := DirPattern(in, d)
		if got != want {
			t.Errorf("DirPattern(%q) = %q, want %q", in, got, want)
		}
		if got != "" && DirPattern(got, d) != got {
			t.Errorf("the pattern of %q is %q", got, DirPattern(got, d))
		}
	}
}
