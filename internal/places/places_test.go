package places

import (
	"reflect"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/extract"
)

// page sets lines in a raster: character c of line l stands at 100*c, 300*l, and is 100 wide and 200 high.
func page(lines ...string) []extract.Word {
	var out []extract.Word
	for l, line := range lines {
		at := 0
		for _, w := range strings.Split(line, " ") {
			n := len([]rune(w))
			if w != "" {
				out = append(out, extract.Word{Text: w, Left: 100 * at, Top: 300 * l, Right: 100 * (at + n), Bottom: 300*l + 200})
			}
			at += n + 1
		}
	}
	return out
}

// at is the spot from character from to character to of a line, in the raster of page.
func at(page, line, from, to int) Spot {
	return Spot{Page: page, Left: 100 * from, Top: 300 * line, Right: 100 * to, Bottom: 300*line + 200}
}

func expect(t *testing.T, what string, got []Spot, want ...Spot) {
	t.Helper()
	if len(got)+len(want) > 0 && !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n%v, want\n%v", what, got, want)
	}
}

const (
	own     = "LI7899999000000123456"
	foreign = "CH1299999000000654321"
)

func TestIBANs(t *testing.T) {
	pages := [][]extract.Word{
		page("Kontoauszug", "IBAN: li78 9999 9000 0001 2345 6 CHF", "an CH1299999000000654321, Muster"),
		page("nichts"),
		page("LI78 9999 9000 Seite", "LI78 9999 9000", "0001 2345 6"),
	}
	expect(t, "own", IBANs(pages, []string{own}), at(1, 1, 6, 32), at(3, 1, 0, 14), at(3, 2, 0, 11))
	expect(t, "both", IBANs(pages[:1], []string{foreign, own}), at(1, 1, 6, 32), at(1, 2, 3, 25))
	expect(t, "none asked for", IBANs(pages, nil))
	expect(t, "not there", IBANs(pages[1:2], []string{own}))
	expect(t, "no pages", IBANs(nil, []string{own}))

	many := make([]string, 60)
	for i := range many {
		many[i] = own
	}
	if got := IBANs([][]extract.Word{page(many...)}, []string{own}); len(got) != Most {
		t.Errorf("%d places", len(got))
	}
}

func TestDate(t *testing.T) {
	w := dates.Window{Today: dates.Date{Y: 2026, M: 12, D: 14}, PastYears: 100, FutureDays: 400}
	d := dates.Date{Y: 2026, M: 11, D: 3}
	pages := [][]extract.Word{
		page("Überweisung 03.11.2026 Musterdorf", "Rechnungsdatum: 3. November 2026", "Lieferung 04.11.2026"),
		page("Datum 3.11.26", "Zürich, 2026-11-03"),
	}
	expect(t, "strongest keyword", Date(pages, d, w, true), at(1, 1, 16, 32))
	expect(t, "every place", Date(pages, d, w, false), at(1, 0, 12, 22), at(1, 1, 16, 32), at(2, 0, 6, 13), at(2, 1, 8, 18))
	expect(t, "printed twice behind the same keyword", Date([][]extract.Word{page("Datum 3.11.2026"), page("x Datum 03.11.2026")}, d, w, true), at(1, 0, 6, 15), at(2, 0, 8, 18))
	expect(t, "no keyword anywhere", Date([][]extract.Word{page("am 3.11.2026 in Zürich")}, d, w, true), at(1, 0, 3, 12))
	expect(t, "another date", Date(pages, dates.Date{Y: 2026, M: 11, D: 5}, w, false))
	expect(t, "over two lines", Date([][]extract.Word{page("bezahlt am 3. November", "2026 in bar")}, d, w, false), at(1, 0, 11, 22), at(1, 1, 0, 4))
}

func TestSender(t *testing.T) {
	pages := [][]extract.Word{
		page("Rechnung", "der MUSTERWERKE und", "weiter"),
		page("Die Straßenbau  Muster AG,", "Muster AG"),
		page("Energiever-", "sorgung Beispiel", "Nah- und Fernverkehr", "A- B"),
	}
	expect(t, "first place", Sender(pages, "muster ag"), at(2, 0, 16, 26))
	expect(t, "other capital letters", Sender(pages, "STRASSENBAU MUSTER"), at(2, 0, 4, 22))
	expect(t, "hyphenated", Sender(pages, "energieversorgung beispiel"), at(3, 0, 0, 11), at(3, 1, 0, 16))
	expect(t, "a hyphen that stays", Sender(pages, "nah- und fernverkehr"), at(3, 2, 0, 20))
	expect(t, "inside another word", Sender(pages, "musterwerk"))
	expect(t, "not printed, then its name", Sender(pages, "", "unbekannt", "Musterwerke"), at(1, 1, 4, 15))
	expect(t, "nothing to look for", Sender(pages, "", "  "))
}

// A word on another line, or left of the one before it, gets a frame of its own.
func TestSameLine(t *testing.T) {
	words := []extract.Word{
		{Text: "Muster", Left: 5000, Top: 100, Right: 5600, Bottom: 300},
		{Text: "AG", Left: 5700, Top: 90, Right: 5900, Bottom: 330}, // a little higher and lower
		{Text: "Zürich", Left: 100, Top: 120, Right: 700, Bottom: 300},
	}
	expect(t, "two parts", Sender([][]extract.Word{words}, "muster ag zürich"), Spot{1, 5000, 90, 5900, 330}, Spot{1, 100, 120, 700, 300})
}
