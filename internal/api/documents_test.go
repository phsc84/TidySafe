package api

import (
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/wire"
)

// newDocumentsUI has four documents from the inbox (A and B waiting, C filed, D in the inbox) and E,
// which is only known from the archive.
func newDocumentsUI(t *testing.T) *testUI {
	u := newFileUI(t)
	u.event(20, "2026-12-05T08:00:00.000Z", "file_detected", fileA, `{"original_name":"scan.pdf"}`)
	u.event(21, "2026-12-06T08:00:00.000Z", "file_detected", fileB, `{"original_name":"brief.pdf"}`)
	u.event(22, "2026-12-04T08:00:00.000Z", "file_detected", fileC, `{"original_name":"alt.pdf"}`)
	u.event(23, "2026-12-07T08:00:00.000Z", "file_detected", fileD, `{"original_name":"neu.pdf"}`)
	u.event(24, "2026-12-05T08:01:00.000Z", "classification", fileA, `{"method":"rule","rule_id":"r-0001","category":"rechnung"}`)
	u.exec(`UPDATE files SET category = 'rechnung', issuer = 'Musterwerk' WHERE file_id = ?`, fileA)
	u.exec(`UPDATE files SET category = 'steuern', issuer = 'Anna' WHERE file_id = ?`, fileC)
	return u
}

func TestDocumentsList(t *testing.T) {
	u := newDocumentsUI(t)
	name := map[string]string{fileA: "A", fileB: "B", fileC: "C", fileD: "D", fileE: "E"}
	for q, want := range map[string]string{
		"":                               "D B A C",
		"?sort=arrived&desc=0":           "C A B D",
		"?sort=name&desc=0":              "B C D A",
		"?sort=name&desc=1":              "A D C B",
		"?sort=method&desc=0":            "B A C D",
		"?sort=sender&desc=0":            "D B C A", // empty first, then Anna, Musterwerk
		"?sort=result&desc=0":            "C D B A",
		"?result=waiting":                "B A",
		"?result=filed":                  "C",
		"?result=blocked":                "",
		"?method=rule":                   "A",
		"?method=user":                   "C",
		"?method=llm":                    "",
		"?category=steuern":              "C",
		"?q=musterWERK":                  "A",
		"?q=Briefe":                      "C",
		"?q=CCCCCCCC":                    "C",
		"?q=" + fileE[:8]:                "",
		"?q=n_u":                         "", // _ is no wildcard
		"?from=2026-12-06":               "D B",
		"?from=2026-12-05&to=2026-12-05": "A",
		"?page=9":                        "D B A C",
	} {
		var got []string
		for _, r := range get[wire.Documents](u, "/v1/documents"+q).Rows {
			got = append(got, name[r.FileID])
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s: %v, want %s", q, got, want)
		}
	}
	b := get[wire.Documents](u, "/v1/documents")
	a, c := b.Rows[2], b.Rows[3]
	if a.Time != "2026-12-05 09:00" || a.Name != "scan LI78 •••• 3456.pdf" || a.Category != "Rechnung" || a.Sender != "Musterwerk" || a.Date != "" || a.Decided != "Rule r-0001" ||
		a.Result != "Waiting for you" || !a.Waiting || a.To.Page != wire.PageWaiting || a.To.ID != "rv-000001" {
		t.Errorf("A: %+v", a)
	}
	if c.Category != "Steuerdokument" || c.Date != "2026-10-01" || c.Decided != "You" || c.Result != "Filed" || c.Place.Folder != "Privat/Briefe/2026" || !c.Place.Exists || c.To.Page != wire.PageDocument {
		t.Errorf("C: %+v", c)
	}
	if b.At != (wire.Pages{Page: 1, Pages: 1, Total: 4}) || b.Filter.Sort != "arrived" || !b.Filter.Desc || b.Filtered || len(b.Categories) != 3 || b.Categories[2].Label != "Steuerdokument" {
		t.Errorf("%+v", b)
	}
	for _, bad := range []string{"result=x", "method=x", "sort=x", "from=7.12.2026", "to=2026-13-01"} {
		if b := get[wire.Documents](u, "/v1/documents?"+bad); b.Problem == "" || len(b.Rows) != 0 {
			t.Errorf("%s: %+v", bad, b)
		}
		if w := u.v1("GET", "/v1/documents.csv?"+bad, nil); w.Code != 422 {
			t.Errorf("csv %s: %d", bad, w.Code)
		}
	}
}

func TestDocumentsCSV(t *testing.T) {
	u := newDocumentsUI(t)
	const fileF = "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
	u.exec(`INSERT INTO files(file_id, first_seen, original_name, type, status, root, rel_path, issuer, last_seq) VALUES (?, '', '=HYPERLINK("x");1.pdf', 'pdf', 'blocked', 'inbox', 'f.pdf', '@Muster', 1)`, fileF)
	u.event(25, "2026-12-07T09:00:00.000Z", "file_detected", fileF, `{}`)
	w := u.v1("GET", "/v1/documents.csv?sort=name&desc=0", nil)
	b := w.Body.String()
	if w.Code != 200 || w.Header().Get("Content-Type") != "text/csv; charset=utf-8" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("csv: %d %v", w.Code, w.Header())
	}
	lines := strings.Split(strings.TrimSuffix(b, "\r\n"), "\r\n")
	want := []string{
		"\ufeffArrived;Original name;Category;Sender;Date;Decided by;Result;Folder;File name;Full place;file_id",
		`2026-12-07 10:00;"'=HYPERLINK(""x"");1.pdf";;'@Muster;;—;Blocked;;;;` + fileF,
	}
	if len(lines) != 6 || lines[0] != want[0] || lines[2] != want[1] { // "=" sorts after "<"
		t.Errorf("csv:\n%s", b)
	}
	if !strings.Contains(b, "alt.pdf;Steuerdokument;Anna;2026-10-01;You;Filed;/Volumes/Archiv/Privat/Briefe/2026;2026-10-01_Anna_Brief.pdf;/Volumes/Archiv/Privat/Briefe/2026/2026-10-01_Anna_Brief.pdf;"+fileC) {
		t.Errorf("filed row:\n%s", b)
	}
	if strings.Contains(b, "9000 0001") || !strings.Contains(b, "scan LI78 •••• 3456.pdf") {
		t.Error("IBAN not masked")
	}
	if strings.Contains(u.v1("GET", "/v1/documents.csv?reveal=1", nil).Body.String(), "•••• 3456") {
		t.Error("reveal=1")
	}
}
