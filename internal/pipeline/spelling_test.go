package pipeline

import (
	"context"
	"fmt"
	"testing"

	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// "Laden" and "Laden AG" are one sender (C118), also where its latest documents are counted or looked up (C257).

// The user has corrected the sender and the payment method of an invoice.
func TestPaymentInAnotherSpelling(t *testing.T) {
	d := paymentsEnv(t)
	invoices := func(sender string, labels, methods []string) { // the oldest first
		for i, m := range methods {
			d.knows(t, archived{rel: fmt.Sprintf("Rechnungen/2026/%s%d.pdf", sender, i), method: "user", category: "rechnung", issuer: labels[i],
				date: fmt.Sprintf("2026-%02d-10", 1+i), payment: m, text: fmt.Sprintf("Rechnungsdatum: 10.%02d.2026", 1+i)})
		}
	}
	invoices("a", []string{"Laden AG", "Laden AG", "Laden", "Laden AG"}, []string{"Karte", "Karte", "Hausbank", "Karte"})
	invoices("b", []string{"Markt GmbH", "Markt", "MARKT"}, []string{"Karte", "Karte", "Karte"})
	w := dates.Window{Today: dates.Date{Y: 2026, M: 12, D: 7}, PastYears: 20, FutureDays: 31}
	for sender, want := range map[string]string{"Laden AG": "", "Laden": "", "Markt": "Karte", "Markt GmbH": "Karte", "Laden Nord": ""} {
		var got *decide.Payment
		var usual map[string]string
		var err error
		d.do(func() {
			got = d.payment("rechnung", sender, "Rechnungsdatum: 10.11.2026", w)
			usual, err = UsualPayments(d.ix.DB(), d.cfg.Policy)
		})
		if err != nil || got == nil || got.Method != want || usual[FoldIssuer(sender)] != want {
			t.Errorf("%s: %+v, proposed %q, want %q (%v)", sender, got, usual[FoldIssuer(sender)], want, err)
		}
	}
}

// A confirmed document keeps the folder of its sender, so the next one still goes there.
func TestConfirmInAnotherSpelling(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	d := e.startProcessing(t)
	id, v := d.tracked(t, e, "Wohnung/2026/Strom 2026-10-01.pdf", docgen.TextPDF(strom+"01.10.2026"))
	values := ConfirmValues{Category: "rechnung", Issuer: "Stromwerk & Soehne", Date: "2026-10-01", LearnScheme: true}
	if _, err := d.ConfirmFile(context.Background(), id, v, values, "ui:admin"); err != nil {
		t.Fatal(err)
	}
	id, v = d.tracked(t, e, "Eingang/abc.pdf", docgen.TextPDF(strom+"20.10.2026"))
	values = ConfirmValues{Category: "rechnung", Issuer: "Stromwerk & Soehne AG", Date: "2026-10-20"}
	if _, err := d.ConfirmFile(context.Background(), id, v, values, "ui:admin"); err != nil {
		t.Fatal(err)
	}
	if got := d.fileRow(t, id); got["dir_pattern"] != "Wohnung/{year}" || got["name_pattern"] != "Strom {date}" {
		t.Errorf("scheme not kept: %v", got)
	}
	d.next(t, e, "scan.pdf", docgen.TextPDF(strom+"01.11.2026"))
	for _, f := range e.files("archive") {
		if f == "Rechnungen/2026/2026-11-01_Stromwerk-Soehne-AG_Rechnung.pdf" {
			t.Errorf("filed in the folder of the category: %v", e.files("archive"))
		}
	}
}
