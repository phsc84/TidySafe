package pipeline

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// Learning from the existing archive (M2.11d, §10.8, C44).

func TestLatestSender(t *testing.T) {
	ref := func(issuer string) reference { return reference{issuer: issuer} }
	if g := latestSender([]reference{ref("A"), ref("a"), ref("A"), ref("Alt")}, ""); len(g) != 3 {
		t.Errorf("a changed label: %v", g)
	}
	if g := latestSender([]reference{ref("A"), ref("B"), ref("A")}, ""); g != nil {
		t.Errorf("undecided: %v", g)
	}
	dated := []reference{{issuer: "A", docDate: "2026-03-01"}, {issuer: "A", docDate: "2026-02-01"}, {issuer: "A", docDate: "2026-01-01"}, {issuer: "Alt", docDate: "2020-01-01"}}
	for date, want := range map[string]int{"2026-04-01": 3, "2026-02-15": 3, "2021-01-01": 0, "2019-01-01": 0} { // C256
		if g := latestSender(dated, date); len(g) != want {
			t.Errorf("a document of %s: %v, want %d", date, g, want)
		}
	}
}

func TestTextTokens(t *testing.T) {
	got := textTokens("UID CHE-123.456.789 MWST, www.Example.org, info@example.org, https://www.shop.example/x, CHE 987 654 321, DE123456789, Tel. 071 123 45 67")
	for _, want := range []string{"id:che123456789", "id:che987654321", "id:de123456789", "web:example.org", "web:shop.example"} {
		if !got[want] {
			t.Errorf("missing %s in %v", want, got)
		}
	}
	if len(got) != 5 {
		t.Errorf("%v", got)
	}
}

// syncAll runs a full reconciliation pass later.
func (r *running) syncAll(e *env) {
	e.clk.Advance(time.Hour)
	for range 50 {
		r.do(r.syncTick)
		pending := false
		r.do(func() { pending = r.run.sync.pending })
		if !pending {
			return
		}
		e.clk.Advance(time.Minute)
	}
	e.t.Fatal("the reconciliation does not end")
}

func TestLearnBankFolders(t *testing.T) {
	e, d := bankEnv(t)
	d.stop()
	e.setPolicy("old_folders: []", "old_folders: [_old]")
	e.writePolicy(e.src)
	e.archive(folderA+"/2026/2026-09_Kontoauszug.pdf", bankStatement(ibanA, "30.09.2026"))
	e.archive(folderA+"/_old/2025/2025-12_Kontoauszug.pdf", bankStatement(ibanA, "31.12.2025"))
	e.archive(folderB+"/_old/2025_Kontoauszug.pdf", bankStatement(ibanB, "31.12.2025")) // only an old one: the folder itself counts
	e.archive(taxAnna+"/2025_Steuerausweis.pdf", certificate("0012345", "31.12.2025"))
	e.archive(taxAnna+"/2025_Steuerausweis_Anhang.pdf", certificate("0012345 Anhang", "31.12.2025"))
	e.archive(taxAnna+"/2024_Steuerausweis.pdf", certificate("0012345", "31.12.2024"))
	e.archive("Bank/Falsch/2026-03_Kontoauszug.pdf", bankStatement(ibanA, "31.10.2026"))                 // name and content disagree
	e.archive("Bank/Beide/2026-10_Kontoauszug.pdf", bankStatement(ibanA+" und "+ibanB, "31.10.2026"))    // whose?
	e.archive("Bank/Brief/2026-10-31_Brief.pdf", docgen.TextPDF("Musterbank\nBrief\nDatum: 31.10.2026")) // no rule
	e.archive("Rechnungen/2026-10_Kontoauszug.pdf", bankStatement(ibanA, "30.10.2026"))                  // not a bank folder
	before := len(e.files("archive"))
	d = e.start(func(o *Options) { o.SkipChecks = true; o.Self = os.Args[0] })
	d.syncAll(e)
	if n := d.queryInt(t, `SELECT COUNT(*) FROM files WHERE method = 'imported'`); n != 6 {
		t.Errorf("learned from %d files, want 6", n)
	}
	events := len(e.events())
	d.syncAll(e)
	if n := len(e.events()); n != events {
		t.Errorf("a second pass adds %d events", n-events)
	}
	e.inbox("a.pdf", bankStatement(ibanA, "29.10.2026"))
	e.inbox("b.pdf", bankStatement(ibanB, "30.10.2026"))
	e.inbox("t.pdf", certificate("0012345", "15.11.2026"))
	if r := d.settle(t, e); r.Counts.Filed != 3 {
		t.Fatalf("%+v %+v", r, d.items(t))
	}
	for _, want := range []string{folderA + "/2026/2026-10_Kontoauszug.pdf", folderB + "/2026_Kontoauszug.pdf", taxAnna + "/2026_Steuerausweis.pdf"} {
		if _, err := os.Stat(filepath.Join(e.root, "archive", want)); err != nil {
			t.Errorf("missing %s; archive: %v", want, e.files("archive"))
		}
	}
	if n := len(e.files("archive")); n != before+3 {
		t.Errorf("%d files in the archive, want %d", n, before+3)
	}

	// At the turn of the year the user moves the documents of the year to _old: nothing is learned.
	dir := filepath.Join(e.root, "archive", filepath.FromSlash(folderA))
	if err := os.Rename(filepath.Join(dir, "2026"), filepath.Join(dir, "_old", "2026")); err != nil {
		t.Fatal(err)
	}
	d.syncAll(e)
	e.inbox("a2.pdf", bankStatement(ibanA, "30.11.2026"))
	if r := d.settle(t, e); r.Counts.Filed != 1 {
		t.Fatalf("%+v", r)
	}
	if _, err := os.Stat(filepath.Join(dir, "2026", "2026-11_Kontoauszug.pdf")); err != nil {
		t.Errorf("after moving to _old: %v", e.files("archive"))
	}
}

func paidInvoice(sender, text string) []byte {
	return docgen.TextPDF(sender + "\nRechnung\nRechnungsdatum: 05.11.2026\n" + text + "\nTotal CHF 80.00")
}

func TestInvoicesByPayment(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	e.setPolicy("payments: {}", "payments: {Hausbank: bank, Karte-Anna: card}")
	e.setPolicy("old_folders: []", "old_folders: [_old]")
	e.setPolicy(`  document:  "{date}_{issuer}_{label}"`, "  document:  \"{date}_{issuer}_{label}\"\n  paid: \"{sender}_{date}_{payment}\"")
	e.setPolicy("    dir: \"Rechnungen/{year}\"\n    template: document", "    dir: \"Rechnungen/{year}\"\n    template: paid")
	for _, n := range []string{
		"2026/Strom & Co_2026-10-20_Hausbank", "2026/Strom & Co_2026-07-21_Hausbank", "_old/2025/Strom & Co_2025-12-20_2-Rechnung_Hausbank",
		"2026/Muster Telefon_2026-10-01_Karte-Anna", "2026/Muster Telefon_2026-09-01_Karte-Anna", "2026/Muster Telefon_2026-08-01_Karte-Anna",
		"2026/Wechselhaft_2026-10-03_Karte-Anna", "2026/Wechselhaft_2026-09-03_Hausbank", "2026/Wechselhaft_2026-08-03_Hausbank",
		"2026/Neuling_2026-10-03_Hausbank", "2026/Neuling_2026-09-03_Hausbank",
		"2026/Laden_2026-10-04_Karte-Anna", "2026/Laden_2026-09-04_Karte-Anna", "2026/Laden_2026-08-04_Karte-Anna",
	} {
		sender, _, _ := strings.Cut(n[strings.LastIndex(n, "/")+1:], "_")
		text := sender + "\nAlte Rechnung " + n
		if sender == "Muster Telefon" { // always charged on the printed day
			day := n[strings.Index(n, "2026-"):][:10]
			text += "\nWird Ihrer Karte belastet am " + day[8:] + "." + day[5:7] + ".2026"
		}
		e.archive("Rechnungen/"+n+".pdf", docgen.TextPDF(text))
	}
	d := e.startProcessing(t)
	d.syncAll(e)
	if n := d.queryInt(t, `SELECT COUNT(*) FROM files WHERE method = 'imported' AND payment IS NOT NULL`); n != 14 {
		t.Fatalf("learned from %d invoices, want 14", n)
	}

	e.inbox("tel.pdf", paidInvoice("Muster Telefon", "Wird Ihrer Karte belastet am 18.11.2026"))
	e.inbox("strom.pdf", paidInvoice("Strom & Co", "Zahlbar bis 05.12.2026"))
	e.inbox("wechsel.pdf", paidInvoice("Wechselhaft", ""))
	e.inbox("neuling.pdf", paidInvoice("Neuling", ""))
	e.inbox("laden.pdf", paidInvoice("Laden", ""))
	if r := d.settle(t, e); r.Counts.Filed != 1 || r.Counts.Review != 4 || r.Counts.Errors != 0 {
		t.Fatalf("%+v", r)
	}
	if _, err := os.Stat(filepath.Join(e.root, "archive/Rechnungen/2026/Muster Telefon_2026-11-18_Karte-Anna.pdf")); err != nil {
		t.Errorf("card payment: %v", e.files("archive/Rechnungen/2026"))
	}
	proposals := map[string]string{}
	ids := map[string]itemRow{}
	for _, it := range d.items(t) {
		var issuer, payment, date, due, fields string
		d.ix.DB().QueryRow(`SELECT proposal_json->>'issuer', COALESCE(proposal_json->>'payment', ''), COALESCE(proposal_json->>'date', ''),
			COALESCE(proposal_json->>'due_date', ''), fields FROM review_items WHERE id = ?`, it.id).Scan(&issuer, &payment, &date, &due, &fields)
		proposals[issuer] = strings.Join([]string{it.reason, payment, date, due, fields}, "|")
		ids[issuer] = it
	}
	for issuer, want := range map[string]string{
		"Strom & Co":  `payment_open|Hausbank||2026-12-05|["date"]`, // the method is clear, the day is not
		"Wechselhaft": `payment_open||||["payment","date"]`,
		"Neuling":     `payment_open||||["payment","date"]`, // fewer than three
		"Laden":       `payment_open|Karte-Anna|||["date"]`, // its printed date was not the payment date before
	} {
		if proposals[issuer] != want {
			t.Errorf("%s: %s, want %s", issuer, proposals[issuer], want)
		}
	}

	it := ids["Strom & Co"]
	v := &ResolveValues{Category: "rechnung", Issuer: "Strom & Co", Date: "2026-12-04"}
	var fe FieldErrors
	if _, err := d.resolve(t, it.id, ActionFile, v, 1); !errors.As(err, &fe) || fe["payment"] == "" {
		t.Errorf("without a payment method: %v", err)
	}
	v.Payment = "Hausbank"
	res, err := d.resolve(t, it.id, ActionFile, v, 1)
	if err != nil || res.Target != "Rechnungen/2026/Strom & Co_2026-12-04_Hausbank.pdf" {
		t.Errorf("filed: %+v %v", res, err)
	}

	// Correcting a name in the archive corrects what is known about the payment.
	dir := filepath.Join(e.root, "archive/Rechnungen/2026")
	if err := os.Rename(filepath.Join(dir, "Wechselhaft_2026-10-03_Karte-Anna.pdf"), filepath.Join(dir, "Wechselhaft_2026-10-04_Hausbank.pdf")); err != nil {
		t.Fatal(err)
	}
	d.syncAll(e)
	const q = `SELECT COUNT(*) FROM files WHERE issuer = 'Wechselhaft' AND payment = 'Hausbank' AND doc_date = '2026-10-04' AND status = 'archived'`
	if d.queryInt(t, q) != 1 {
		t.Error("the renamed invoice keeps its old payment")
	}
	e.inbox("wechsel2.pdf", paidInvoice("Wechselhaft", "Nochmals"))
	d.settle(t, e)
	its := d.items(t)
	var payment string
	d.ix.DB().QueryRow(`SELECT COALESCE(proposal_json->>'payment', '') FROM review_items WHERE id = ?`, its[len(its)-1].id).Scan(&payment)
	if payment != "Hausbank" {
		t.Errorf("after the correction the last three agree: %q", payment)
	}
	if _, err := d.cmd(t, "reindex"); err != nil || d.queryInt(t, q) != 1 {
		t.Errorf("reindex: %v", err)
	}
}

// Senders are told apart by what points to one of them, not by any name in the text.
func TestRecognizeSenderByText(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	old := func(sender, date, text string) {
		e.archive("Rechnungen/2026/2026-"+date+"_"+sender+"_Rechnung.pdf", docgen.TextPDF(text+"\nRechnung "+date))
	}
	for _, m := range []string{"07-01", "08-01", "09-01"} {
		old("Wasserwerk-Nord", m, "Gemeinde\nUID CHE-123.456.789\nZahlbar an Beispielbank") // its label is not in the text
		old("Bergbahn", m, "BB AG\nwww.example.org\nZahlbar an Beispielbank")
	}
	old("Beispielbank", "09-15", "Beispielbank\nKontofuehrung")
	for i, s := range []string{"Schule", "Feuerwehr"} { // both are paid through the same IBAN, nothing else tells them apart
		old(s, "09-2"+string(rune(0x30+i)), "Stadt Musterdorf\nIBAN "+ibanB)
	}
	e.setPolicy(`  "LI7899999000000123456": Privat`, `  "LI7899999000000123456": Privat # only this one is ours`)
	d := e.startProcessing(t)
	d.syncAll(e)
	in := func(name, text string) {
		e.inbox(name, docgen.TextPDF(text+"\nRechnungsdatum: 05.11.2026\nneu"))
	}
	in("w.pdf", "Gemeinde\nUID CHE-123.456.789\nZahlbar an Beispielbank")
	in("b.pdf", "BB AG\ninfo@example.org\nZahlbar an Beispielbank")
	in("k.pdf", "Unbekannt AG\nZahlbar an Beispielbank") // the bank's name stands in everybody's invoices
	in("s.pdf", "Stadt Musterdorf\nIBAN "+ibanB)
	if r := d.settle(t, e); r.Counts.Filed != 2 || r.Counts.Review != 2 || r.Counts.Errors != 0 {
		t.Fatalf("%+v", r)
	}
	got := strings.Join(e.files("archive/Rechnungen/2026"), " ")
	for _, want := range []string{"2026-11-05_Wasserwerk-Nord_Rechnung.pdf", "2026-11-05_Bergbahn_Rechnung.pdf"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s: %s", want, got)
		}
	}
	var open int
	for _, it := range d.items(t) {
		var senders, category, sender string
		d.ix.DB().QueryRow(`SELECT COALESCE(proposal_json->>'issuers', ''), COALESCE(proposal_json->>'category', ''), COALESCE(proposal_json->>'issuer', '') FROM review_items WHERE id = ?`, it.id).Scan(&senders, &category, &sender)
		if it.reason == "sender_open" && strings.Contains(senders, "Schule") && strings.Contains(senders, "Feuerwehr") && category == "rechnung" {
			open++
		} else if it.reason != "like_archived" || sender != "" { // a similar form does not name the sender (§10.9)
			t.Errorf("%s: %s %s %s", it.id, it.reason, senders, sender)
		}
	}
	if open != 1 {
		t.Error("the possible senders are not proposed")
	}
}

// A free suffix tells invoices of the same day apart or notes what was paid (§11.1, C48).
func TestSuffix(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	e.setPolicy("payments: {}", "payments: {Hausbank: bank, Karte-Anna: card}")
	e.setPolicy(`  document:  "{date}_{issuer}_{label}"`, "  document:  \"{date}_{issuer}_{label}\"\n  paid: \"{sender}_{date}_{payment}\"")
	e.setPolicy("    dir: \"Rechnungen/{year}\"\n    template: document", "    dir: \"Rechnungen/{year}\"\n    template: paid")
	for _, m := range []string{"08", "09", "10"} {
		name := "Modehaus_2026-" + m + "-01_Karte-Anna"
		if m == "09" {
			name += "_VW-Polo-Rechnung" // the user's own suffix does not disturb the history
		}
		e.archive("Rechnungen/2026/"+name+".pdf", docgen.TextPDF("Modehaus\nIhrer Karte belastet am 01."+m+".2026"))
	}
	d := e.startProcessing(t)
	d.syncAll(e)
	in := func(name, text string) itemRow {
		t.Helper()
		e.inbox(name, paidInvoice("Modehaus", "Ihrer Karte belastet am 27.11.2026\n"+text))
		d.settle(t, e)
		its := d.items(t)
		if len(its) == 0 {
			return itemRow{}
		}
		return its[len(its)-1]
	}
	has := func(want ...string) {
		t.Helper()
		got := strings.Join(e.files("archive/Rechnungen/2026"), " ")
		for _, w := range want {
			if !strings.Contains(" "+got+" ", " "+w+" ") {
				t.Errorf("missing %s in %s", w, got)
			}
		}
	}
	if it := in("1.pdf", "erste"); it.id != "" {
		t.Fatalf("the first invoice is clear: %+v", it)
	}
	has("Modehaus_2026-11-27_Karte-Anna.pdf")

	// A second one of the same day: not "_2", the user is asked.
	it := in("2.pdf", "zweite")
	if it.reason != "name_taken" {
		t.Fatalf("second invoice: %+v", it)
	}
	v := &ResolveValues{Category: "rechnung", Issuer: "Modehaus", Date: "2026-11-27", Payment: "Karte-Anna", Suffix: "a/b", LearnScheme: true}
	var fe FieldErrors
	if _, err := d.resolve(t, it.id, ActionFile, v, 1); !errors.As(err, &fe) || fe["suffix"] == "" {
		t.Errorf("invalid suffix: %v", err)
	}
	v.Suffix = "_bezahlt-CHF-99.00 "
	if _, err := d.resolve(t, it.id, ActionFile, v, 1); err != nil {
		t.Fatal(err)
	}
	has("Modehaus_2026-11-27_Karte-Anna_bezahlt-CHF-99.00.pdf")
	if f := d.fileRow(t, it.fileID); f["name_pattern"] != "" {
		t.Errorf("the suffix was learned: %v", f)
	}

	// Undo keeps it, and approving files it under the same name again.
	if _, err := d.undo(t, it.fileID); err != nil {
		t.Fatal(err)
	}
	its := d.items(t)
	if _, err := d.resolve(t, its[len(its)-1].id, ActionApprove, nil, 1); err != nil {
		t.Fatal(err)
	}
	has("Modehaus_2026-11-27_Karte-Anna_bezahlt-CHF-99.00.pdf")

	// With a name of the user's own, and too long together.
	it = in("3.pdf", "dritte")
	v.Name, v.Suffix, v.LearnScheme = "Eigener Name", strings.Repeat("x", 100), false
	if _, err := d.resolve(t, it.id, ActionFile, v, 1); !errors.As(err, &fe) || fe["suffix"] == "" {
		t.Errorf("too long: %v", err)
	}
	v.Suffix = "Teil 2"
	if _, err := d.resolve(t, it.id, ActionFile, v, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.root, "archive/Rechnungen/2026/Eigener Name_Teil 2.pdf")); err != nil {
		t.Error(err)
	}
	if n := d.queryInt(t, `SELECT COUNT(*) FROM files WHERE payment = 'Karte-Anna' AND status = 'archived'`); n != 6 {
		t.Errorf("invoices with their payment method: %d", n)
	}
}

// While the archive teaches, a waiting document is decided again and again; only a new result is
// journaled (C50).
func TestDecisionJournaledOnce(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t)
	e.inbox("brief.pdf", docgen.TextPDF("Wasserwerk\nUID CHE-123.456.789\nRechnungsdatum: 05.11.2026"))
	d.settle(t, e)
	n := len(e.events())
	if c := e.count("decision", nil); c != 1 {
		t.Fatalf("decisions: %d", c)
	}
	teach := func(sender, text string) {
		e.archive("Rechnungen/2026/2026-10-0"+string(rune('1'+len(e.files("archive"))))+"_"+sender+"_Rechnung.pdf", docgen.TextPDF(text))
		d.syncAll(e)
	}
	teach("Andere", "Andere AG\neins")
	before := len(e.events())
	d.settle(t, e)
	d.settle(t, e)
	if got := len(e.events()); got != before || before == n {
		t.Errorf("an unchanged decision adds %d events", got-before)
	}
	teach("Wasserwerk", "Wasserwerk\nUID CHE-123.456.789\neins")
	d.settle(t, e)
	if c := e.count("decision", nil); c != 2 {
		t.Errorf("a new decision is journaled once: %d", c)
	}
	d.settle(t, e)
	if c := e.count("decision", nil); c != 2 {
		t.Errorf("decisions: %d", c)
	}
	// What the audit trail needs: what pointed to the sender, and the document with the scheme.
	for _, r := range eventsNamed(e.events(), "classification") {
		if r.Data["method"] == "archive" && (r.Data["scheme_ref"] == "" || !strings.Contains(fmt.Sprint(r.Data["features"]), "wasserwerk")) {
			t.Errorf("classification: %v", r.Data)
		}
	}
}
