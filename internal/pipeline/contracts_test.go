package pipeline

import (
	"fmt"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/scan"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// Contracts, documents that are no references, and start dates (§10.4, §10.8, C264–C266).

const contractList = `contracts: {"K-100200-1": Anna, "K-100200-2": Berta, "K-100200-3": Carla, "K-900900": Anna}`

func phoneBill(number, date string) []byte {
	return docgen.TextPDF("Telemuster AG\nRechnung für Mobiltelefon und Internet\nKundennummer " + number + "\nDatum: " + date)
}

// Two contracts of one sender have their own name and folder, and a third one is not filed as one of them.
func TestContracts(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	e.setPolicy("contracts: {}", contractList)
	d := e.startProcessing(t)
	teach := func(name, number, date, label string) {
		t.Helper()
		if r := d.next(t, e, name, phoneBill(number, date)); r.Counts.Review != 1 {
			t.Fatalf("%s: %+v, filed %v", name, r.Counts, e.files("archive"))
		}
		iso := date[6:] + "-" + date[3:5] + "-" + date[:2]
		d.fileLast(t, &ResolveValues{Category: "rechnung", Issuer: "Telemuster_" + label, Date: iso, Dir: "Telefon/" + label, Name: iso + " " + label, LearnScheme: true})
	}
	teach("a1.pdf", "K-100200-1", "01.09.2026", "Anna")
	teach("b1.pdf", "K-100200-2", "02.09.2026", "Berta") // not the folder of Anna, although the sender is the same
	for _, c := range []struct{ name, number, date, want string }{
		{"a2.pdf", "K-100200-1", "01.10.2026", "Telefon/Anna/2026-10-01 Anna.pdf"},
		{"b2.pdf", "k 100200.2", "02.10.2026", "Telefon/Berta/2026-10-02 Berta.pdf"},
		{"a3.pdf", "K-900900", "01.11.2026", "Telefon/Anna/2026-11-01 Anna.pdf"}, // her new number
	} {
		if r := d.next(t, e, c.name, phoneBill(c.number, c.date)); r.Counts.Filed != 1 {
			t.Errorf("%s: %+v", c.name, r.Counts)
		}
		if got := strings.Join(e.files("archive"), "|"); !strings.Contains(got, c.want) {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	cls := eventsNamed(e.events(), "classification")
	if c := cls[len(cls)-1]; c.Data["key_kind"] != "contract" || c.Data["issuer"] != "Telemuster_Anna" {
		t.Errorf("classification: %v", c.Data)
	}
	for name, number := range map[string]string{"c1.pdf": "K-100200-3", "none.pdf": "", "both.pdf": "K-100200-1 und K-100200-2"} {
		if r := d.next(t, e, name, phoneBill(number, "15.11.2026")); r.Counts.Filed != 0 || r.Counts.Review != 1 {
			t.Errorf("%s: %+v %v", name, r.Counts, e.files("archive"))
		}
		it := d.items(t)
		if got := d.queryStr(t, `SELECT COALESCE(proposal_json->>'issuer', '') || COALESCE(proposal_json->>'name_pattern', '') FROM review_items WHERE id = '`+it[len(it)-1].id+`'`); strings.Contains(got, "Anna") || strings.Contains(got, "Berta") {
			t.Errorf("%s: proposed like another contract: %s", name, got)
		}
	}
}

// A document that prints the number of a contract but looks like none of its documents is not filed like them.
func TestContractInAnotherDocument(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	e.setPolicy("contracts: {}", contractList)
	d := e.startProcessing(t)
	d.next(t, e, "a1.pdf", phoneBill("K-100200-1", "01.10.2026"))
	d.fileLast(t, &ResolveValues{Category: "rechnung", Issuer: "Telemuster", Date: "2026-10-01"})
	letter := docgen.TextPDF("Telemuster AG\nVertragsbedingungen: Kündigung, Haftung, Gerichtsstand und Datenschutz, Mindestlaufzeit, Umzug, Todesfall, Gewährleistung\nVertrag K-100200-1\nDatum: 05.11.2026")
	if r := d.next(t, e, "letter.pdf", letter); r.Counts.Filed != 0 || r.Counts.Review != 1 {
		t.Errorf("%+v %v", r.Counts, e.files("archive"))
	}
}

func TestContractKey(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("contracts: {}", contractList)
	e.writePolicy(e.src)
	d := e.start()
	d.do(func() {
		key := func(text string) string {
			k := d.contractKey(text)
			if len(k) == 0 {
				return ""
			}
			return k[0].Hash
		}
		anna := key("Vertrag K-100200-1")
		for text, want := range map[string]bool{
			"Vertrag K1002001, Seite 1":     true,
			"Vertrag k.100200 1":            true,
			"K-900900":                      true, // another number of the same contract
			"K-100200-1 und K-900900":       true,
			"XK-100200-1":                   false,
			"K-100200-12":                   false,
			"Verträge K-100200-1, K1002002": false,
			"":                              false,
		} {
			if got := key(text); anna == "" || (got == anna) != want || !want && got != "" {
				t.Errorf("%q: %q", text, got)
			}
		}
		if other := key("K-100200-2"); other == "" || other == anna {
			t.Error("two contracts with the same key")
		}
	})
}

const (
	premiumBill = "Musterkasse Genossenschaft\nMonatsbeitrag Einzahlung Betrag zahlbar Franchise"
	benefits    = "Musterkasse Genossenschaft\nBehandlung Arzt Apotheke Selbstbehalt Erstattung"
)

// A sender whose invoices are references also sends documents that are in another main folder without a category.
func TestDocumentsElsewhere(t *testing.T) {
	d := newEnv(t).start()
	bill := archived{rel: "Rechnungen/2026/a.pdf", method: "user", category: "rechnung", issuer: "Musterkasse", date: "2026-10-01", text: premiumBill + " www.musterkasse.example"}
	look := func(text string) (*decide.Proposal, *senderHint) {
		var pr *decide.Proposal
		var hint *senderHint
		d.do(func() {
			pr, hint = d.archiveMatch(&study{fileID: fmt.Sprintf("%064x", 99), name: "neu.pdf", facts: d.factsOf(extract.TypePDF, text+" www.musterkasse.example")})
		})
		return pr, hint
	}
	d.knows(t, bill)
	d.do(func() { _, _ = d.ix.DB().Exec(`UPDATE files SET issuer_text = 'musterkasse'`) })
	if pr, _ := look(benefits); pr == nil {
		t.Error("with nothing else in the archive, the sender decides")
	}
	d.knows(t, archived{rel: "Versicherung/Briefe/b.pdf", text: benefits + " www.musterkasse.example"})
	if pr, hint := look(benefits); pr != nil || hint == nil || hint.issuer != "Musterkasse" || len(hint.categories) != 0 {
		t.Errorf("a benefit statement is proposed as %+v, known: %+v", pr, hint)
	}
	if pr, _ := look("Musterkasse\nEinladung Mitgliederversammlung Vorstand Traktanden"); pr != nil {
		t.Errorf("like none of them, but filed as %+v", pr)
	}
	if pr, _ := look(premiumBill); pr == nil || pr.Category != "rechnung" {
		t.Errorf("an invoice like the others: %+v", pr)
	}
}

// The user's own street at the beginning of the documents of many senders is none of them.
func TestOwnAddressIsNoSender(t *testing.T) {
	d := newEnv(t).start()
	var docs []archived
	for i, s := range []string{"Alpha", "Beta", "Gamma"} {
		docs = append(docs, archived{rel: fmt.Sprintf("Rechnungen/2026/%d.pdf", i), method: "user", category: "rechnung", issuer: s, date: "2026-10-01", text: s + "\nAnna Muster\nMühleweg 5"})
	}
	d.knows(t, docs...)
	is := func(name string) (out bool) {
		d.do(func() { out = d.ofMany(fmt.Sprintf("%064x", 99), name) })
		return out
	}
	if is("Mühleweg") {
		t.Error("three senders are not many")
	}
	d.knows(t, archived{rel: "Rechnungen/2026/9.pdf", method: "user", category: "rechnung", issuer: "Delta", date: "2026-10-01", text: "Delta\nANNA MUSTER\nMUEHLEWEG 5"})
	for name, want := range map[string]bool{"MUEHLEWEG": true, "Mühleweg": true, "Anna Muster": true, "Alpha": false, "Mühle": false} {
		if got := is(name); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func policyOf(date, begins string) string {
	return "Musterassekuranz\nPolice Hausrat Gebäude Haftpflicht Deckung Prämie\nDatum: " + date + "\nGültig ab: " + begins
}

// A policy has the date of its beginning, if those before it have (C266).
func TestStartDateIsLearned(t *testing.T) {
	old := func(year int, name string) archived {
		return archived{rel: "Versicherung/Policen/" + name + ".pdf", text: policyOf(fmt.Sprintf("07.11.%d", year-1), fmt.Sprintf("01.01.%d", year))}
	}
	odd := archived{rel: "Versicherung/Policen/Police 2022-11-07.pdf", text: policyOf("07.11.2022", "01.01.2023")}
	for _, c := range []struct {
		name, want, source string
		docs               []archived
	}{
		{"all of them", "2027-01-01", "start", []archived{old(2026, "Police 2026-01-01"), old(2025, "Police 2025-01-01")}},
		{"most of them", "2027-01-01", "start", []archived{old(2026, "Police 2026-01-01"), old(2025, "Police 2025-01-01"), odd}},
		{"only one", "2026-11-07", "generic", []archived{old(2026, "Police 2026-01-01")}},
		{"dated by the letter", "2026-11-07", "generic", []archived{old(2026, "Police 2025-11-07"), old(2025, "Police 2024-11-07")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newEnv(t).start()
			d.knows(t, c.docs...)
			d.do(func() {
				dec := d.study(&study{fileID: fmt.Sprintf("%064x", 99), name: "neu.pdf", facts: d.factsOf(extract.TypePDF, policyOf("07.11.2026", "01.01.2027")),
					in: decide.Input{Stable: true, TypeOK: true, Mode: "live"}}, true)
				if pr := dec.Proposal; dec.Kind != decide.Review || pr == nil || pr.Date != c.want || pr.DateSource != c.source {
					t.Errorf("%+v %+v", dec, pr)
				}
			})
		})
	}
}

// A day after the window counts only if the document begins on it.
func TestStartDateAfterTheWindow(t *testing.T) {
	d := newEnv(t).start()
	now := d.clk.Now()
	v := ConfirmValues{Category: "versicherung", Issuer: "Musterassekuranz", Date: "2027-03-01"}
	for text, wrong := range map[string]bool{policyOf("07.11.2026", "01.03.2027"): false, policyOf("07.11.2026", "01.04.2027"): true, "": true} {
		if _, errs := checkConfirm(d.cfg.Policy, v, text, now); (errs["date"] != "") != wrong {
			t.Errorf("%q: %v", text, errs)
		}
		d.do(func() {
			if _, ok := d.correctedDate("Police 2026-11-07", "Police 2027-03-01", dates.Date{Y: 2026, M: 11, D: 7}, text); ok == wrong {
				t.Errorf("renamed, %q: %v", text, ok)
			}
		})
	}
}

// The suffix that describes a contract is proposed if its latest three invoices have it (C267).
func TestSuffixOfContract(t *testing.T) {
	long := strings.Repeat("a", 90)
	for _, c := range []struct {
		name, number, suffixes, want string // the newest first
	}{
		{"all the same", "K-100200-1", "Hausrat Hausrat Hausrat", "Hausrat"},
		{"an older one differs", "K-100200-1", "Hausrat Hausrat Hausrat Alt", "Hausrat"},
		{"the newest differs", "K-100200-1", "Neu Hausrat Hausrat Hausrat", ""},
		{"one has none", "K-100200-1", "Hausrat - Hausrat", ""},
		{"none", "K-100200-1", "- - -", ""},
		{"only two", "K-100200-1", "Hausrat Hausrat", ""},
		{"too long", "K-100200-1", long + " " + long + " " + long, ""},
		{"of another contract", "K-100200-2", "Hausrat Hausrat Hausrat", ""},
		{"without a contract", "", "Hausrat Hausrat Hausrat", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := paymentsEnv(t, contractList)
			for i, s := range strings.Fields(c.suffixes) {
				day := fmt.Sprintf("2026-%02d-03", 10-i)
				name := "Versicherer_" + day + "_Hausbank"
				if s != "-" {
					name += "_" + s
				}
				ids := d.knows(t, archived{rel: "Rechnungen/2026/" + name + ".pdf", method: "user", category: "rechnung", issuer: "Versicherer", date: day, payment: "Hausbank", text: "Police K-100200-1"})
				d.do(func() {
					if _, err := d.renewKeys(ids[0], "Police K-100200-1"); err != nil {
						t.Error(err)
					}
				})
			}
			d.do(func() {
				w := dates.Window{Today: dates.Date{Y: 2026, M: 12, D: 7}, PastYears: 20, FutureDays: 31}
				if got := d.payment("rechnung", "Versicherer", "Police "+c.number, w); got == nil || got.Suffix != c.want {
					t.Errorf("%+v, want %q", got, c.want)
				}
			})
		})
	}
}

// The proposed suffix is in the name of an invoice that is filed without a question, and in the proposal otherwise.
func TestSuffixIsFiled(t *testing.T) {
	d := paymentsEnv(t)
	d.do(func() {
		day := dates.Result{Date: dates.Date{Y: 2026, M: 11, D: 3}, Found: true}
		in := decide.Input{Stable: true, TypeOK: true, Mode: "live", Archive: &decide.Proposal{Category: "rechnung", Issuer: "Versicherer"},
			Payment: &decide.Payment{Method: "Karte", DateFrom: decide.PrintedInvoice, Invoice: day, Suffix: "Hausrat"}}
		dec := decide.Decide(in)
		req, err := d.moveRequest(scan.Entry{Name: "x.pdf"}, strings.Repeat("a", 64), extract.TypePDF, dec, extract.Facts{}, "live")
		if err != nil || dec.Kind != decide.File || req.Names[0] != "Versicherer_2026-11-03_Karte_Hausrat.pdf" || req.Names[1] != "Versicherer_2026-11-03_Karte_Hausrat_2.pdf" {
			t.Errorf("%+v %v %v", dec, req.Names, err)
		}
		in.Payment.Method = ""
		if dec := decide.Decide(in); dec.Kind != decide.Review || dec.Proposal.Suffix != "Hausrat" {
			t.Errorf("%+v %+v", dec, dec.Proposal)
		}
	})
}

// A sender with "+" or an apostrophe teaches from its name, and is found in the text in another spelling (C268).
func TestSenderWithApostrophe(t *testing.T) {
	d := paymentsEnv(t)
	d.do(func() {
		for issuer, text := range map[string]string{"L'Exemple": "Rechnung von l’exemple ag", "M+W-Muster": "Rechnung von m + w muster"} {
			got := d.importTarget("Rechnungen/2026/"+issuer+"_2026-11-03_Hausbank.pdf", nil)
			if got == nil || got.parsed.Issuer != issuer || got.payment != "Hausbank" {
				t.Errorf("%s: %+v", issuer, got)
			}
			if d.issuerIn(text, issuer) == "" {
				t.Errorf("%s is not found in %q", issuer, text)
			}
			errs := FieldErrors{}
			if checkIssuer(issuer, errs); len(errs) > 0 {
				t.Errorf("%s: %v", issuer, errs)
			}
		}
		if issuerKey("L'Exemple") != issuerKey("L’Exemple AG") {
			t.Error("two senders by the kind of apostrophe")
		}
	})
}
