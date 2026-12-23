package api

import (
	"fmt"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/wire"
)

// trailUI has an invoice that was checked several times, approved with changes and taken back, and a
// bank statement filed by a rule into the folder of an account.
func trailUI(t *testing.T) *testUI {
	u := newReviewUI(t)
	p := u.backend.view.Policy
	p.UI.ArchiveShownAs = `M:\Archiv`
	p.Payments = map[string]string{"Hausbank": "bank"}
	p.NameTemplates["paid"] = "{sender}_{date}_{payment}"
	c := p.Categories["rechnung"]
	c.Template = "paid"
	p.Categories["rechnung"] = c
	k := p.Categories["konto"]
	k.SeparateBy = config.SeparateByAccount
	p.Categories["konto"] = k
	u.backend.texts[fileD] = "IBAN LI78 9999 9000 0001 2345 6"

	seq, minute := 100, 0
	add := func(file, event, data string) {
		seq++
		u.event(seq, fmt.Sprintf("2026-12-13T20:%02d:00.000Z", minute), event, file, data)
	}
	class := `{"method":"archive","category":"rechnung","issuer":"Muster & Co","key_kind":"text","features":["web:muster.example","id:che123456789"],"ref_file_id":"` + fileC + `","scheme_ref":"` + fileC + `","dir_pattern":"","name_pattern":""}`
	add(fileA, "ingest_result", `{"status":"ok","dst_name":"Invoice-1.pdf","intent_seq":1}`)
	for i := range 4 {
		minute = 2 * i
		id := fmt.Sprintf("rv-00010%d", i)
		add(fileA, "file_detected", `{"original_name":"Invoice-1.pdf"}`)
		add(fileA, "extraction_done", `{"page_count":5,"ocr_used":false}`)
		add(fileA, "classification", class)
		add(fileA, "decision", `{"decision":"review","reason":"payment_open","mode":"dry_run","date":"","payment":"Hausbank"}`)
		add(fileA, "action_intent", `{"op":"to_review","dst":{"root":"review","path":"x.pdf"}}`)
		add(fileA, "action_result", `{"op":"to_review","status":"dry_run"}`)
		add(fileA, "review_created", `{"review_id":"`+id+`","virtual":true,"proposal":{"method":"archive","category":"rechnung","issuer":"Muster & Co","payment":"Hausbank"}}`)
	}
	u.exec(`UPDATE files SET original_name = 'Invoice-1.pdf', status = 'review', category = 'rechnung', issuer = 'Muster & Co', method = 'archive' WHERE file_id = ?`, fileA)
	u.exec(`UPDATE review_items SET reason = 'payment_open', fields = '["date"]', proposal_json = '{"method":"archive","category":"rechnung","issuer":"Muster & Co","payment":"Hausbank"}' WHERE id = 'rv-000001'`)

	minute = 30
	add(fileD, "file_detected", `{"original_name":"neu.pdf"}`)
	add(fileD, "extraction_done", `{"page_count":1,"ocr_used":true}`)
	add(fileD, "classification", `{"method":"rule","rule_id":"r-0007","category":"konto","issuer":"Musterbank","scheme_ref":"`+fileC+`","dir_pattern":"Bank/Anna/{year}","name_pattern":"{year}-{month}_Kontoauszug"}`)
	add(fileD, "decision", `{"decision":"file","reason":"rule_match","mode":"dry_run","date":"2026-11-30","date_source":"rule"}`)
	add(fileD, "action_intent", `{"op":"file","dst":{"root":"archive_root","path":"Bank/Anna/2026/2026-11_Kontoauszug.pdf"}}`)
	add(fileD, "action_result", `{"op":"file","status":"dry_run"}`)
	u.exec(`UPDATE files SET category = 'konto', issuer = 'Musterbank', doc_date = '2026-11-30', method = 'rule' WHERE file_id = ?`, fileD)
	return u
}

// decided is who decided what, and what happened.
func (u *testUI) decided(id string) string {
	u.t.Helper()
	b := get[wire.Document](u, "/v1/documents/"+id)
	var s []string
	for _, d := range b.Decided {
		s = append(s, d.What, d.Value, d.By, d.Why)
		if d.Like != "" {
			s = append(s, "like", d.Like)
		}
	}
	for _, st := range b.Steps {
		s = append(s, st.Title)
		s = append(s, st.Lines...)
		s = append(s, st.Repeat)
	}
	return strings.Join(strings.Fields(strings.Join(s, " ")), " ")
}

func TestTrail(t *testing.T) {
	u := trailUI(t)
	has := func(id string, want ...string) string {
		t.Helper()
		s := u.decided(id)
		for _, x := range want {
			if !strings.Contains(s, x) {
				t.Errorf("%.4s lacks %q: %s", id, x, s)
			}
		}
		return s
	}
	has(fileA,
		"Category Rechnung Learned from your archive recognized by the company number CHE123456789 and the web address muster.example like 2026-10-01_Anna_Brief.pdf",
		"Sender Muster & Co Learned from your archive",
		"Paid on Open the document cannot tell when it was paid",
		"Paid with Hausbank Learned from your archive the sender's latest three invoices were paid this way",
		`Folder Rechnungen\‹year› Settings folder of the category Rechnung`,
		"File name Muster & Co_‹paid on›_Hausbank.pdf Settings name template of the category Rechnung",
		"Arrived through iCloud Copied into the inbox as Invoice-1.pdf",
		"Read Text recognized in the image (OCR), 7 pages",
		"Would ask you Everything is prepared", "Checked 3 more times with the same result, last on 2026-12-13 21:06.")
	if n := strings.Count(u.decided(fileA), "Would ask you"); n != 1 {
		t.Errorf("the same decision is told %d times", n)
	}
	has(fileD,
		"Category Kontoauszug Rule r-0007", "Date 2026-11-30 Rule r-0007 it says where the date stands",
		`Folder Bank\Anna\2026 Learned from your archive as for the other documents of this account, Privat like 2026-10-01_Anna_Brief.pdf`,
		"File name 2026-11_Kontoauszug.pdf Learned from your archive",
		"Text recognized in the image (OCR), 1 page", `Would file it As M:\Archiv\Bank\Anna\2026\2026-11_Kontoauszug.pdf`)

	// The user approves with changes; later it is moved by hand.
	u.event(300, "2026-12-13T21:00:00.000Z", "review_resolved", fileA,
		`{"review_id":"rv-000001","action":"file","values":{"category":"rechnung","issuer":"Muster & Söhne","date":"2026-12-04","payment":"Hausbank","suffix":"bezahlt-CHF-99.00","dir":"","name":""}}`)
	u.exec(`UPDATE files SET status = 'archived', root = 'archive_root', rel_path = 'Rechnungen/2026/Muster & Söhne_2026-12-04_Hausbank_bezahlt-CHF-99.00.pdf', issuer = 'Muster & Söhne', doc_date = '2026-12-04' WHERE file_id = ?`, fileA)
	has(fileA, "Sender Muster & Söhne You", "Paid on 2026-12-04 You", "Category Rechnung Learned from your archive",
		"Paid with Hausbank Learned from your archive", "Settings name template of the category Rechnung; suffix added by you",
		"You approved and filed it You changed sender: Muster & Co → Muster & Söhne You added date: 2026-12-04 You added suffix: bezahlt-CHF-99.00")
	u.event(301, "2026-12-14T09:00:00.000Z", "archive_moved", fileA,
		`{"from":{"root":"archive_root","path":"Rechnungen/2026/a.pdf"},"to":{"root":"archive_root","path":"Wohnen/b.pdf"}}`)
	u.exec(`UPDATE files SET rel_path = 'Wohnen/b.pdf' WHERE file_id = ?`, fileA)
	has(fileA, "Folder Wohnen You", "File name b.pdf You", `You moved or renamed it From M:\Archiv\Rechnungen\2026\a.pdf To M:\Archiv\Wohnen\b.pdf`)

	// Proposals of the language model: what it read, against what is known.
	model := func(seq int, data string, proposal string) string {
		u.event(seq, "2026-12-14T10:00:00.000Z", "classification", fileB, `{"method":"llm","model":"gemma4:12b","confidence_pm":990,"dir_pattern":"","name_pattern":"",`+data+`}`)
		u.event(seq+1, "2026-12-14T10:00:00.000Z", "decision", fileB, `{"decision":"review","reason":"llm_proposal","mode":"dry_run","date":"2026-12-01","date_source":"llm"}`)
		u.event(seq+2, "2026-12-14T10:00:00.000Z", "review_created", fileB, `{"review_id":"rv-000002","proposal":`+proposal+`}`)
		return u.decided(fileB)
	}
	for i, c := range []struct{ data, proposal, want string }{
		{`"category":"steuern","issuer":"Amt","issuer_read":"Amt"`, `{"method":"llm","category":"steuern","issuer":"Amt","date":"2026-12-01","date_source":"llm"}`,
			"Category Steuerdokument Language model a suggestion; please check it Sender Amt Language model it stands in the document Date 2026-12-01 Language model it is printed in the document"},
		{`"category":"steuern","issuer":"Muster","issuer_read":"Muster AG"`, `{"method":"llm","category":"steuern","issuer":"Muster"}`, "Sender Muster Language model it read “Muster AG”, which your archive calls “Muster”"},
		{`"category":"steuern","issuer":"Muster","issuer_read":"Bank","sender_categories":["steuern","konto"]`, `{"method":"llm","category":"steuern","issuer":"Muster"}`,
			"several kinds of documents, or this one is of another kind than usual Sender Muster Learned from your archive the sender is known"},
		{`"category":"","issuer":"","issuer_read":"Erfunden <b>"`, `{"method":"llm","category":"","issuer":"","issuers":["Erfunden <b>"]}`,
			"Category Open the language model found no matching category Sender Open the language model read “Erfunden <b>”, but that does not stand in the document"},
	} {
		if s := model(400+10*i, c.data, c.proposal); !strings.Contains(s, c.want) || strings.Contains(s, "990") {
			t.Errorf("model %d: %s", i, s[:min(len(s), 900)])
		}
	}

}
