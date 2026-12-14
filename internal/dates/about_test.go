package dates

import "testing"

func TestAboutYear(t *testing.T) {
	jan := Date{Y: 2026, M: 1, D: 20}
	for text, want := range map[string]int{
		"Lohnausweis Jahr 2025 von 01.01.2025 bis 31.12.2025 Datum 20.01.2026":         2025,
		"Lohnausweis für die Steuererklärung E von 1.1.2025 bis 31.12.2025, 20.1.2026": 2025,
		"Kostenzusammenstellung für das Jahr 2025, gedruckt am 20.01.2026":             2025,
		"Steuerjahr: 2025 Vorjahr 2024":                                                2025,
		"Kontoübersicht per 31.12.2025, erstellt am 20.01.2026":                        2025,
		"AHV-Nr. 1.1.2025 Geburtsdatum 31.12.2025 Jahr von bis Muster 20.01.2026":      2025,
		"Eintritt 01.01.2025 Name Muster Austritt 31.12.2025 Datum 20.01.2026":         2025,
		"Saldo 31.12.2025, gültig ab 01.01.2026":                                       2026, // end and beginning of two years
		"Vorsorgeausweis gültig ab 01.01.2026":                                         2026, // nothing stated: the date
		"Steuerausweis 2025 und Steuerausweis 2024":                                    2026, // two years: the date
		"Rückblick auf das Jahr 2019":                                                  2026, // not this or last year
		"Vertrag vom 01.01.2024 bis 31.12.2026":                                        2026, // several years
		"Bescheinigung Nr. 2025123":                                                    2026, // part of a number
		"":                                                                             2026,
	} {
		if got := AboutYear(text, jan); got != want {
			t.Errorf("%q: %d, want %d", text, got, want)
		}
	}
}
