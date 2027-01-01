package api

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/wire"
)

// The folders of other similar documents are offered for the date of this one (§10.9, C125).
func TestSimilarFolders(t *testing.T) {
	pr := &decide.Proposal{Date: "2026-04-15", Dirs: []string{"Wohnen/{year}/{month}", "Ferienhaus"}}
	if got := similarFolders(pr); !slices.Equal(got, []string{"Wohnen/2026/04", "Ferienhaus"}) {
		t.Errorf("%v", got)
	}
	pr.Date = ""
	if got := similarFolders(pr); !slices.Equal(got, []string{"Wohnen/‹year›/‹month›", "Ferienhaus"}) {
		t.Errorf("without a date: %v", got)
	}
}

// similarUI has an invoice like one in the archive that TidySafe only tracks.
func similarUI(t *testing.T) *testUI {
	u := newReviewUI(t)
	invoices(u).UI.ArchiveShownAs = `M:\Archiv`
	u.exec(`UPDATE review_items SET reason = 'like_archived', fields = '["date","issuer"]', proposal_json = '{"method":"precedent","category":"rechnung"}' WHERE id = 'rv-000001'`)
	u.exec(`UPDATE files SET method = NULL, doc_date = NULL, rel_path = 'Rechnungen/2025/Musteramt_2025-12-23_Karte-Anna_Vignette.pdf' WHERE file_id = ?`, fileC)
	u.event(3, "2026-12-07T07:30:00.000Z", "classification", fileA, `{"method":"precedent","ref_file_id":"`+fileC+`"}`)
	return u
}

// The values of the similar document are offered, those TidySafe knows before those in its name (C215).
func TestSimilarValues(t *testing.T) {
	u := similarUI(t)
	check := func(what string, want *wire.Like) {
		t.Helper()
		if got := u.item("rv-000001").Like; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", what, got, want)
		}
	}
	check("tracked file", &wire.Like{Sender: "Musteramt", Payment: "Karte-Anna", Suffix: "Vignette"})
	u.exec(`UPDATE files SET category = 'rechnung', issuer = 'Muster-Amt', payment = 'Hausbank' WHERE file_id = ?`, fileC)
	check("known document", &wire.Like{Sender: "Muster-Amt", Payment: "Hausbank", Suffix: "Vignette"})
	u.exec(`UPDATE files SET payment = 'Alte Karte' WHERE file_id = ?`, fileC)
	check("a method that is not in the policy any more", &wire.Like{Sender: "Muster-Amt", Suffix: "Vignette"})

	u.exec(`UPDATE files SET category = 'steuern', payment = NULL WHERE file_id = ?`, fileC)
	check("no invoice", &wire.Like{Sender: "Muster-Amt"})
	u.event(4, "2026-12-07T07:40:00.000Z", "review_resolved", fileC, `{"action":"file","values":{"suffix":"Kopie"}}`)
	check("the suffix the user entered", &wire.Like{Sender: "Muster-Amt", Suffix: "Kopie"})
	u.exec(`UPDATE files SET issuer = 'LI78 9999 9000 0001 2345 6' WHERE file_id = ?`, fileC)
	check("masked", &wire.Like{Suffix: "Kopie"})
	u.exec(`UPDATE files SET status = 'gone' WHERE file_id = ?`, fileC)
	check("not in the archive any more", nil)
}

// All similar documents are shown, each with its folder: every year, they often have the same name (C261).
func TestAlsoSimilar(t *testing.T) {
	u := similarUI(t)
	u.exec(`UPDATE files SET rel_path = 'Steuern/2024/10_Brief.pdf' WHERE file_id = ?`, fileC)
	u.exec(`UPDATE files SET status = 'archived', method = NULL, doc_date = NULL, rel_path = 'Steuern/2023/10_Brief.pdf' WHERE file_id = ?`, fileB)
	check := func(what, ids string, link string, also ...wire.Fact) {
		t.Helper()
		u.event(4, "2026-12-07T07:35:00.000Z", "classification", fileA, `{"method":"precedent","ref_file_id":"`+fileC+`","ref_file_ids":[`+ids+`]}`)
		w := u.item("rv-000001")
		var got []wire.Fact
		for _, f := range w.Facts {
			if f.Name == "Also similar" {
				got = append(got, f)
			}
		}
		if w.Source.Link != link || !reflect.DeepEqual(w.Source.To, fileTarget(fileC)) || !reflect.DeepEqual(got, also) {
			t.Errorf("%s: %+v, %+v", what, w.Source, got)
		}
		u.exec(`DELETE FROM events WHERE seq = 4`)
	}
	check("two", `"`+fileC+`","`+fileB+`"`, "10_Brief.pdf in 2024", wire.Fact{Name: "Also similar", Link: "10_Brief.pdf in 2023", To: fileTarget(fileB)})
	check("one", `"`+fileC+`"`, "10_Brief.pdf in 2024")
	check("one that is not known any more", `"`+fileC+`","`+strings.Repeat("9", 64)+`"`, "10_Brief.pdf in 2024")
	u.exec(`UPDATE files SET rel_path = '10_Brief.pdf' WHERE file_id = ?`, fileC)
	check("in no folder", `"`+fileC+`"`, "10_Brief.pdf")
}
