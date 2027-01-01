package api

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/wire"
)

// call is one command the UI gave to the daemon.
type call struct {
	id, action, actor string
	v                 *pipeline.ResolveValues
	version           int64
	ids               []string
	versions          []int64
	elsewhere         []string // of ids: not filed where the list showed
	confirm           pipeline.ConfirmValues
}

func (f *fakeBackend) Text(fileID string) string { return f.texts[fileID] }

func (f *fakeBackend) Preview(_ context.Context, fileID string, n int) ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	if fileID != fileA || n > 2 {
		return nil, pipeline.ErrNoDocument
	}
	return []byte(fmt.Sprintf("png %d", n)), nil
}

func (f *fakeBackend) Words(_ context.Context, fileID string) ([][]extract.Word, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.words[fileID], nil
}

func (f *fakeBackend) OpenDocument(fileID string) (*os.File, string, error) {
	if f.err != nil {
		return nil, "", f.err
	}
	if fileID != fileA {
		return nil, "", pipeline.ErrNoDocument
	}
	file, err := os.Open(f.document)
	return file, `Rechnung "März".pdf`, err
}

func (f *fakeBackend) ResolveItem(_ context.Context, id, action string, v *pipeline.ResolveValues, version int64, actor string) (pipeline.ResolveResult, error) {
	f.calls = append(f.calls, call{id: id, action: action, v: v, version: version, actor: actor})
	return pipeline.ResolveResult{ReviewID: id, Target: "Rechnungen/2026/x.pdf"}, f.err
}

func (f *fakeBackend) BulkApproveItems(_ context.Context, items []pipeline.BulkItem, actor string) (pipeline.BulkResult, error) {
	c := call{actor: actor}
	for _, i := range items {
		c.ids, c.versions = append(c.ids, i.ID), append(c.versions, i.Version)
		if !i.Wanted(f.target) {
			c.elsewhere = append(c.elsewhere, i.ID)
		}
	}
	f.calls = append(f.calls, c)
	return f.bulk, f.err
}

var (
	fileA = strings.Repeat("a", 64) // a rule proposal, supervised
	fileB = strings.Repeat("b", 64) // no date
	fileC = strings.Repeat("c", 64) // archived reference of B
	fileD = strings.Repeat("d", 64) // virtual
)

// newReviewUI has an approvable item, an incomplete one, an unfiled one and a virtual one.
func newReviewUI(t *testing.T) *testUI {
	u := newTestUI(t)
	p := u.backend.view.Policy
	p.Runtime.Mode = config.ModeSupervised
	p.Paths.ArchiveRoot = "/Volumes/Archiv"
	p.Categories = map[string]config.Category{
		"steuern":  {Dir: "Steuern/{year}", Template: "document", Label: "Steuerdokument", Precedence: 10},
		"rechnung": {Dir: "Rechnungen/{year}", Template: "document", Label: "Rechnung", Precedence: 90},
		"konto":    {Dir: "Bank/{year}", Template: "statement", Label: "Kontoauszug", Precedence: 40},
	}
	p.NameTemplates = map[string]string{"document": "{date}_{issuer}_{label}", "statement": "{date}_{issuer}_{label}{account?}"}
	p.Accounts = map[string]string{"LI7899999000000123456": "Privat"}
	u.backend.texts = map[string]string{fileA: "Konto LI78 9999 9000 0001 2345 6 an CH12 9999 9000 0006 5432 1"}

	file := `INSERT INTO files(file_id, first_seen, original_name, type, status, root, rel_path, doc_date, method, last_seq) VALUES (?, '', ?, 'pdf', ?, ?, ?, ?, ?, 1)`
	u.exec(file, fileA, "scan LI78 9999 9000 0001 2345 6.pdf", "review", "review", "aaaaaaaaaaaa_scan.pdf", nil, "rule")
	u.exec(file, fileB, "<i>brief</i>.pdf", "review", "review", "bbbbbbbbbbbb_brief.pdf", nil, "archive")
	u.exec(file, fileC, "alt.pdf", "archived", "archive_root", "Privat/Briefe/2026/2026-10-01_Anna_Brief.pdf", "2026-10-01", "user")
	u.exec(file, fileD, "neu.pdf", "inbox", "inbox", "neu.pdf", nil, nil)
	u.event(1, "2026-12-07T07:00:00.000Z", "extraction_done", fileA, `{"page_count":7,"ocr_used":true}`)
	u.event(2, "2026-12-07T07:00:00.000Z", "classification", fileB, `{"method":"archive","ref_file_id":"`+fileC+`"}`)
	item := `INSERT INTO review_items(id, file_id, created_seq, created_at, reason, fields, proposal_json, status, virtual, version) VALUES (?, ?, ?, '2026-12-07T08:00:00.000Z', ?, ?, ?, ?, ?, ?)`
	u.exec(item, "rv-000001", fileA, 10, "supervised", `[]`, `{"method":"rule","rule_id":"r-0001","category":"rechnung","issuer":"Musterwerk","date":"2026-11-03"}`, "open", 0, 3)
	u.exec(item, "rv-000002", fileB, 11, "no_date", `["date"]`, `{"method":"archive","category":"steuern","issuer":"Anna","dir_pattern":"Privat/Briefe/{year}"}`, "open", 0, 1)
	u.exec(item, "rv-000003", fileC, 12, "no_rule", nil, nil, "unfiled", 0, 2)
	u.exec(item, "rv-000004", fileD, 13, "no_rule", nil, nil, "open", 1, 1)
	return u
}

// Every reason to halt has words (C130).
func TestHaltTexts(t *testing.T) {
	for _, reason := range []string{pipeline.HaltCircuitBreaker, pipeline.HaltJournalFailure, pipeline.HaltIndexFailure, pipeline.HaltRecoveryConflict,
		pipeline.HaltRecoveryMissing, pipeline.HaltRecoveryFailed, pipeline.HaltMoveUnfinished, pipeline.HaltInternalError, pipeline.HaltChainMismatch, pipeline.HaltConfigTamper} {
		if haltTexts[reason] == "" {
			t.Errorf("%s has no text", reason)
		}
	}
	if haltText("new") == "" {
		t.Error("no text for an unknown reason")
	}
}

func (u *testUI) item(id string) wire.Waiting {
	u.t.Helper()
	return get[wire.Waiting](u, "/v1/waiting/"+id)
}

// waiting is the list on the Dashboard: ID, folder, file and what is missing.
func (u *testUI) waiting() string {
	u.t.Helper()
	var rows []string
	for _, r := range get[wire.Dashboard](u, "/v1/dashboard").Waiting {
		row := strings.TrimSpace(r.ID + " " + r.Place.Folder + " " + r.Place.File + " " + strings.Join(r.Open, ","))
		if r.Selectable {
			row += " *"
		}
		rows = append(rows, row)
	}
	return strings.Join(rows, "; ")
}

// TestWaiting: the Dashboard lists every open review item, oldest first (C103).
func TestWaiting(t *testing.T) {
	u := newReviewUI(t)
	b := get[wire.Dashboard](u, "/v1/dashboard")
	if len(b.Waiting) != 2 || !b.Bulk || b.Waiting[0].Name != "scan LI78 •••• 3456.pdf" || b.Waiting[0].Reason != "Your approval" || b.Waiting[0].Age != "2 h" ||
		b.Waiting[0].Version != 3 || b.Waiting[1].Name != "<i>brief</i>.pdf" || b.Waiting[1].Reason != "No date" {
		t.Errorf("%+v", b)
	}
	// Only complete proposals can be selected; the virtual item is missing.
	if s := u.waiting(); s != "rv-000001 Rechnungen/2026 2026-11-03_Musterwerk_Rechnung.pdf *; rv-000002 Privat/Briefe/‹year› ‹date›_Anna_Steuerdokument.pdf date" {
		t.Error(s)
	}
	// The name is taken: the list shows the one the document gets (C221), and an invoice named by payment
	// needs a suffix from the user first (C48).
	u.exec("UPDATE files SET rel_path = 'Rechnungen/2026/2026-11-03_Musterwerk_Rechnung.pdf' WHERE file_id = ?", fileC)
	if s := u.waiting(); !strings.Contains(s, "2026-11-03_Musterwerk_Rechnung_2.pdf *;") {
		t.Error(s)
	}
	u.exec("UPDATE files SET rel_path = 'Rechnungen/2026/Musterwerk_2026-11-03_Hausbank.pdf' WHERE file_id = ?", fileC)
	const proposal = `{"method":"rule","rule_id":"r-0001","category":"rechnung","issuer":"Musterwerk","date":"2026-11-03"}`
	u.exec("UPDATE review_items SET proposal_json = ? WHERE id = 'rv-000001'", strings.Replace(proposal, "}", `,"payment":"Hausbank"}`, 1))
	p := u.backend.view.Policy
	docs := p.Categories["rechnung"]
	paid := docs
	paid.Template = "paid"
	p.Categories["rechnung"], p.NameTemplates["paid"], p.Payments = paid, "{sender}_{date}_{payment}", map[string]string{"Hausbank": ""}
	if s := u.waiting(); !strings.Contains(s, "Musterwerk_2026-11-03_Hausbank_2.pdf;") {
		t.Error(s)
	}
	p.Categories["rechnung"] = docs
	u.exec("UPDATE files SET rel_path = 'Privat/Briefe/2026/2026-10-01_Anna_Brief.pdf' WHERE file_id = ?", fileC)
	// A folder to choose: not together with others, unseen (C218).
	reason := func(r string) { u.exec("UPDATE review_items SET reason = ? WHERE id = 'rv-000001'", r) }
	reason("folder_open")
	if s := u.waiting(); strings.Contains(s, "*") {
		t.Errorf("can be approved with others: %s", s)
	}
	reason("supervised")
	// Live: no bulk approve. Dry run: the virtual item, until a later decision replaces it.
	u.backend.view.Policy.Runtime.Mode = config.ModeLive
	if b := get[wire.Dashboard](u, "/v1/dashboard"); b.Bulk {
		t.Error("bulk approve in live mode")
	}
	u.backend.view.Policy.Runtime.Mode = config.ModeDryRun
	if s := u.waiting(); !strings.HasSuffix(s, "; rv-000004 ‹category› ‹category›.pdf category") {
		t.Errorf("virtual item missing in dry run: %s", s)
	}
	u.event(20, "2026-12-07T09:00:00.000Z", "decision", fileD, `{}`)
	if strings.Contains(u.waiting(), "rv-000004") {
		t.Error("outdated virtual item")
	}
	u.exec(`UPDATE review_items SET status = 'resolved' WHERE status = 'open'`)
	if s := u.waiting(); s != "" {
		t.Error(s)
	}
}

func TestWaitingPages(t *testing.T) {
	u := newReviewUI(t)
	for i := 100; i < 150; i++ {
		u.exec(`INSERT INTO review_items(id, file_id, created_seq, created_at, reason, status) VALUES (?, ?, ?, '', 'no_rule', 'open')`, fmt.Sprintf("rv-%06d", i), fileA, i)
	}
	first, second := get[wire.Dashboard](u, "/v1/dashboard"), get[wire.Dashboard](u, "/v1/dashboard?waiting_page=2")
	if len(first.Waiting) != 50 || len(second.Waiting) != 2 || first.WaitingAt != (wire.Pages{Page: 1, Pages: 2, Total: 52}) || second.WaitingAt.Page != 2 {
		t.Errorf("%d %+v and %d %+v", len(first.Waiting), first.WaitingAt, len(second.Waiting), second.WaitingAt)
	}
}

func TestReviewItem(t *testing.T) {
	u := newReviewUI(t)
	b := u.item("rv-000001")
	if b.Version != 3 || !b.CanFile || b.CanTry || b.CanReopen || !b.Masked || b.Images.Pages != 5 || b.Images.More != "First 5 of 7 pages" || b.Source.Text != "Rule r-0001" ||
		b.Values.Sender != "Musterwerk" || b.Values.Date != "2026-11-03" || b.Values.Category != "rechnung" || b.Preview.Folder != "Rechnungen/2026" || b.Preview.File != "2026-11-03_Musterwerk_Rechnung" ||
		b.Preview.Place.Full != "/Volumes/Archiv/Rechnungen/2026/2026-11-03_Musterwerk_Rechnung.pdf" || len(b.Preview.Open) != 0 || !slices.Contains(b.Folders, "Privat/Briefe/2026") {
		t.Errorf("%+v", b)
	}
	s := u.flat("/v1/waiting/rv-000001")
	for _, want := range []string{"Pages 7", "read by OCR", "CH12 •••• 4321, LI78 •••• 3456 (Privat)"} {
		if !strings.Contains(s, want) {
			t.Errorf("item lacks %q: %s", want, s)
		}
	}
	if strings.Contains(s, "9000 0001") || strings.Contains(s, "LI7899999") {
		t.Error("IBAN shown")
	}
	if !strings.Contains(u.flat("/v1/waiting/rv-000001?reveal=1"), "LI7899999000000123456") {
		t.Error("reveal=1 does not reveal")
	}

	// The archive match names its reference; the learned folder is the one of the live target.
	b = u.item("rv-000002")
	if b.Source.Text != "Like an earlier document of this sender" || b.Source.Link != "2026-10-01_Anna_Brief.pdf" || b.Preview.Place.Folder != "Privat/Briefe/‹year›" ||
		b.Preview.Place.File != "‹date›_Anna_Steuerdokument.pdf" || strings.Join(b.Preview.Open, ",") != "date" {
		t.Errorf("archive match: %+v", b)
	}
	if b = u.item("rv-000003"); !b.CanReopen || b.CanFile || b.Position != 0 {
		t.Errorf("unfiled item: %+v", b)
	}
	if b = u.item("rv-000004"); b.CanFile || b.CanReopen {
		t.Errorf("a virtual item has actions: %+v", b)
	}
	for _, id := range []string{"rv-999999", "x", "rv-000001%27"} {
		if w := u.v1("GET", "/v1/waiting/"+id, nil); w.Code != 404 {
			t.Errorf("%s: %d", id, w.Code)
		}
	}
	// Values in the address do nothing.
	if s := u.flat("/v1/waiting/rv-000001?category=steuern&issuer=Fremd&sender=Fremd"); strings.Contains(s, "Fremd") {
		t.Error("values of the address are used")
	}
}

func TestDocumentFiles(t *testing.T) {
	u := newReviewUI(t)
	u.backend.document = filepath.Join(t.TempDir(), "x.pdf")
	if err := os.WriteFile(u.backend.document, []byte("%PDF-<script>"), 0o600); err != nil {
		t.Fatal(err)
	}
	base := "/v1/documents/" + fileA
	w := u.v1("GET", base+"/pages/2", nil)
	if w.Code != 200 || w.Body.String() != "png 2" || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("page: %d %v", w.Code, w.Header())
	}
	w = u.v1("GET", base+"/original", nil)
	if cd := w.Header().Get("Content-Disposition"); w.Code != 200 || w.Body.String() != "%PDF-<script>" || !strings.HasPrefix(cd, "attachment;") ||
		!strings.Contains(cd, "M%C3%A4rz") || w.Header().Get("Content-Type") != "application/octet-stream" {
		t.Errorf("original: %d %v", w.Code, w.Header())
	}
	if w := u.v1("GET", "/v1/documents/..%2f..%2fetc/original", nil); w.Code != 404 {
		t.Errorf("no ID: %d", w.Code)
	}
	for _, p := range []string{base + "/pages/1", base + "/original"} {
		if w := u.v1("GET", p, nil, "Authorization", ""); w.Code != 401 {
			t.Errorf("%s without a token: %d", p, w.Code)
		}
	}
	for err, code := range map[error]int{control.Errorf(control.CodeBusy, "full"): 503, context.DeadlineExceeded: 504} {
		u.backend.err = err
		if w := u.v1("GET", base+"/pages/1", nil); w.Code != code {
			t.Errorf("%v: %d", err, w.Code)
		}
	}
}

// Folders have the separator of the full path, and the form takes both (C130).
func TestFolderSeparator(t *testing.T) {
	u := newReviewUI(t)
	u.backend.view.Policy.UI.ArchiveShownAs = `M:\Archiv`
	b := u.item("rv-000001")
	if p := b.Preview.Place; p.Folder != `Rechnungen\2026` || p.Full != `M:\Archiv\Rechnungen\2026\2026-11-03_Musterwerk_Rechnung.pdf` || b.Preview.Folder != `Rechnungen\2026` ||
		!slices.Contains(b.Folders, `Privat\Briefe\2026`) {
		t.Errorf("item: %+v", b)
	}
	if s := u.waiting(); !strings.Contains(s, `Rechnungen\2026 2026-11-03`) {
		t.Errorf("Dashboard: %s", s)
	}
	u.backend.target = "A/B/x.pdf"
	for _, dir := range []string{`A\B`, "A/B"} {
		req := wire.FileRequest{Version: 3, Values: wire.Values{Category: "rechnung", Sender: "Muster", Date: "2026-11-03", Folder: dir}, Expect: `M:\Archiv\A\B\x.pdf`}
		done, _ := pageOf[wire.Done](t, u.v1("POST", "/v1/waiting/rv-000001/file", req))
		if c := u.backend.calls[len(u.backend.calls)-1]; c.v == nil || c.v.Dir != "A/B" {
			t.Errorf("%s: filed under %+v", dir, c.v)
		}
		if !strings.Contains(done.Message, `was filed as A\B\x.pdf.`) {
			t.Errorf("message after filing: %s", done.Message)
		}
	}
}

// A category with one folder per account (C42): the known folder is the target; without one the
// item cannot be approved and asks for the folder.
func TestReviewFolderOfAccount(t *testing.T) {
	u := newReviewUI(t)
	p := u.backend.view.Policy
	c := p.Categories["rechnung"]
	c.SeparateBy = config.SeparateByAccount
	p.Categories["rechnung"] = c
	if b := u.item("rv-000001").Preview; b.Place.Folder != "‹folder of this account›" || strings.Join(b.Open, ",") != "folder of this account" || !b.OnlyUserKnows {
		t.Errorf("unknown account: %+v", b)
	}
	if s := u.waiting(); strings.Contains(s, "*") {
		t.Errorf("an item without a folder can be approved: %s", s)
	}
	// The folder of a similar document is not that of this account, also in an item from an earlier version (C208).
	u.exec("UPDATE review_items SET reason = 'like_archived', proposal_json = json_set(proposal_json, '$.method', 'precedent', '$.dir_pattern', 'Bank/Bruno 002/{year}') WHERE id = 'rv-000001'")
	if b := u.item("rv-000001").Preview; b.Place.Folder != "‹folder of this account›" || !b.OnlyUserKnows {
		t.Errorf("folder of a similar document: %+v", b)
	}
	if s := u.waiting(); strings.Contains(s, "*") {
		t.Errorf("an item with the folder of another account can be approved: %s", s)
	}
	u.exec(`UPDATE files SET category = 'rechnung', dir_pattern = 'Bank/Anna 001/{year}', rel_path = 'Bank/Anna 001/2026/x.pdf' WHERE file_id = ?`, fileC)
	for _, id := range []string{fileA, fileC} {
		u.exec(`INSERT INTO sender_keys(file_id, kind, hash) VALUES (?, 'account', 'h')`, id)
	}
	u.backend.texts[fileC] = "Konto 4711 001" // the number of something else (C254)
	if b := u.item("rv-000001").Preview; b.Place.Folder != "‹folder of this account›" {
		t.Errorf("folder with the number of another document: %+v", b)
	}
	u.backend.texts[fileC] = "Kontoauszug" // 001 is the user's own
	if b := u.item("rv-000001").Preview; b.Place.Folder != "Bank/Anna 001/2026" || len(b.Open) != 0 {
		t.Errorf("known account: %+v", b)
	}
	if s := u.waiting(); !strings.Contains(s, "*") {
		t.Errorf("an item with a known folder cannot be approved: %s", s)
	}
}

// Invoices named by payment (C44): what is known is filled in, the rest is asked for.
func TestReviewPayment(t *testing.T) {
	u := newReviewUI(t)
	invoices(u)
	u.exec(`UPDATE review_items SET reason = 'payment_open', fields = '["date"]', proposal_json = ? WHERE id = 'rv-000001'`,
		`{"method":"archive","category":"rechnung","issuer":"Muster & Co","payment":"Hausbank","due_date":"2026-12-05"}`)
	b := u.item("rv-000001")
	if b.Values.Payment != "Hausbank" || !b.Preview.Paid || b.Preview.Place.Folder != "Rechnungen/‹year›" || b.Preview.Place.File != "Muster & Co_‹paid on›_Hausbank.pdf" ||
		strings.Join(b.Preview.Open, ",") != "paid on" || !strings.Contains(b.Printed, "2026-12-05") || !slices.ContainsFunc(b.Payments, func(o wire.Option) bool { return o.ID == "Karte-Anna" }) {
		t.Errorf("%+v", b)
	}
	if s := u.waiting(); !strings.HasPrefix(s, "rv-000001 Rechnungen/‹year› Muster & Co_‹paid on›_Hausbank.pdf paid on;") {
		t.Errorf("queue: %s", s)
	}
	file := func(v wire.Values) pipeline.ResolveValues {
		t.Helper()
		u.backend.target = "x.pdf"
		w := u.v1("POST", "/v1/waiting/rv-000001/file", wire.FileRequest{Version: 3, Values: v, Expect: "/Volumes/Archiv/x.pdf"})
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return *u.backend.calls[len(u.backend.calls)-1].v
	}
	if v := file(wire.Values{Category: "rechnung", Sender: "Muster & Co", Date: "2026-12-04", Payment: "Hausbank"}); v.Payment != "Hausbank" || v.Date != "2026-12-04" {
		t.Errorf("%+v", v)
	}
	// Other categories have no payment, whatever is sent.
	if v := file(wire.Values{Category: "steuern", Sender: "Amt", Date: "2026-12-04", Payment: "Hausbank"}); v.Payment != "" {
		t.Errorf("payment of another category: %+v", v)
	}
	u.exec(`UPDATE review_items SET reason = 'sender_open', proposal_json = ? WHERE id = 'rv-000001'`, `{"method":"archive","category":"rechnung","issuer":"","issuers":["Schule","Feuerwehr"]}`)
	if b := u.item("rv-000001"); !slices.Equal(b.Senders, []string{"Schule", "Feuerwehr"}) {
		t.Errorf("possible senders: %v", b.Senders)
	}
}

// Dry run: the window shows the result, and nothing can be filed (C45).
func TestTryInDryRun(t *testing.T) {
	u := newReviewUI(t)
	u.backend.view.Policy.Runtime.Mode = config.ModeDryRun
	if b := u.item("rv-000004"); !b.CanTry || b.CanFile || b.Preview.Place.Folder != "‹category›" || b.Preview.Place.File != "‹category›.pdf" || strings.Join(b.Preview.Open, ",") != "category" {
		t.Errorf("%+v", b)
	}
}

// Working through Waiting for you (C52, C103): the documents around an item, and the next one after a decision.
func TestReviewNextDocument(t *testing.T) {
	u := newReviewUI(t) // oldest first: 1, 2; 3 is unfiled, 4 virtual
	at := func(id string) string {
		b := u.item(id)
		return fmt.Sprintf("%s<%d/%d>%s", b.Prev, b.Position, b.Total, b.Next)
	}
	if s := at("rv-000001") + " " + at("rv-000002"); s != "<1/2>rv-000002 rv-000001<2/2>" {
		t.Error(s)
	}
	done, _ := pageOf[wire.Done](t, u.v1("POST", "/v1/waiting/rv-000002/unfile", wire.VersionRequest{Version: 1}))
	if done.Next == nil || done.Next.Page != wire.PageDashboard {
		t.Errorf("after the last one: %+v", done.Next)
	}
	// In dry run the count has what waits there, too.
	u.backend.view.Policy.Runtime.Mode = config.ModeDryRun
	if s := u.shellNow(); s.Waiting != 3 || !strings.Contains(s.ModeText, "Nothing is moved or renamed.") {
		t.Errorf("dry run: %+v", s)
	}
	if s := at("rv-000004"); s != "rv-000002<3/3>" {
		t.Errorf("virtual item: %s", s)
	}
}

func TestBulkApprove(t *testing.T) {
	u := newReviewUI(t)
	u.backend.target = "A/x.pdf"
	if w := u.v1("POST", "/v1/waiting/approve", wire.ApproveRequest{Items: []wire.ItemVersion{{ID: "rv-000001", Version: 3}}}); w.Code != 400 || len(u.backend.calls) != 0 {
		t.Errorf("without a place: %d", w.Code)
	}
	u.backend.bulk = pipeline.BulkResult{Done: []pipeline.ResolveResult{{}, {}}}
	done, _ := pageOf[wire.Done](t, u.v1("POST", "/v1/waiting/approve", wire.ApproveRequest{Items: []wire.ItemVersion{{ID: "rv-000002", Version: 1, Expect: "/Volumes/Archiv/B/x.pdf"}, {ID: "rv-000001", Version: 3, Expect: "/Volumes/Archiv/A/x.pdf"}}}))
	if c := u.backend.calls[0]; !slices.Equal(c.elsewhere, []string{"rv-000002"}) || fmt.Sprintf("%v %v %s", c.ids, c.versions, c.actor) != "[rv-000002 rv-000001] [1 3] pc:TEST-PC" || done.Message != "2 documents were filed." || done.Filed != 2 {
		t.Errorf("%+v %+v", c, done)
	}
}
