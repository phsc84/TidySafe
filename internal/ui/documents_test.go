package ui

import (
	"regexp"
	"strings"
	"testing"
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

func TestDocumentsPage(t *testing.T) {
	u := newDocumentsUI(t)
	name := map[string]string{"/waiting/rv-000001": "A", "/waiting/rv-000002": "B", "/documents/" + fileC: "C", "/documents/" + fileD: "D", "/documents/" + fileE: "E"}
	docs := func(path string) string { // the documents listed, in order
		t.Helper()
		w := u.page(path)
		if w.Code != 200 {
			t.Errorf("%s: %d", path, w.Code)
		}
		var out []string
		for _, m := range regexp.MustCompile(`<tr><td class="muted">[^<]*</td><td title="[^"]*"><a href="([^"]+)">`).FindAllStringSubmatch(w.Body.String(), -1) {
			out = append(out, name[m[1]])
		}
		return strings.Join(out, " ")
	}
	for path, want := range map[string]string{
		"/documents":                               "D B A C",
		"/documents?sort=arrived&dir=asc":          "C A B D",
		"/documents?sort=name":                     "B C D A",
		"/documents?sort=name&dir=desc":            "A D C B",
		"/documents?sort=method":                   "B A C D",
		"/documents?sort=sender":                   "D B C A", // empty first, then Anna, Musterwerk
		"/documents?sort=result":                   "C D B A",
		"/documents?result=waiting":                "B A",
		"/documents?result=filed":                  "C",
		"/documents?result=blocked":                "",
		"/documents?method=rule":                   "A",
		"/documents?method=user":                   "C",
		"/documents?method=llm":                    "",
		"/documents?category=steuern":              "C",
		"/documents?q=musterWERK":                  "A",
		"/documents?q=Briefe":                      "C",
		"/documents?q=CCCCCCCC":                    "C",
		"/documents?q=" + fileE[:8]:                "",
		"/documents?q=n_u":                         "", // _ is no wildcard
		"/documents?from=2026-12-06":               "D B",
		"/documents?from=2026-12-05&to=2026-12-05": "A",
		"/documents?page=9":                        "D B A C",
	} {
		if got := docs(path); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
	w := u.page("/documents")
	body, plain := w.Body.String(), text(w)
	for _, want := range []string{"2026-12-05 09:00 scan LI78 •••• 3456.pdf Rechnung Musterwerk — Rule r-0001 Waiting for you",
		"2026-12-04 09:00 alt.pdf Steuerdokument Anna 2026-10-01 You Filed /Volumes/Archiv/Privat/Briefe/2026 Copy 2026-10-01_Anna_Brief.pdf",
		"Archive Waiting for you", "neu.pdf — — — — In the inbox", "Page 1/1 · 4 documents"} {
		if !strings.Contains(plain, want) {
			t.Errorf("documents lack %q", want)
		}
	}
	for _, want := range []string{`data-copy-text="/Volumes/Archiv/Privat/Briefe/2026"`, `<option value="steuern">Steuerdokument</option>`, `href="/documents" accesskey="2" title="Alt+2" aria-current="page"`,
		`<th class="w-time" aria-sort="descending"><a class="sort" href="/documents?dir=asc&amp;sort=arrived">Arrived <span aria-hidden="true">▼</span></a></th>`,
		`href="/documents.csv"`, `<table class="documents top" data-columns="documents">`} {
		if !strings.Contains(body, want) {
			t.Errorf("documents lack %s", want)
		}
	}
	if strings.Contains(body, "9000 0001") || strings.Contains(body, "<i>") || strings.Contains(body, "x.pdf") {
		t.Error("IBAN, markup, or a document only known from the archive")
	}
	if t.Failed() {
		t.Log(plain)
	}
	// Filters stay when sorting, and in the CSV link.
	b := u.page("/documents?result=waiting&q=a").Body.String()
	for _, want := range []string{`href="/documents?dir=asc&amp;q=a&amp;result=waiting&amp;sort=name"`, `href="/documents.csv?q=a&amp;result=waiting"`} {
		if !strings.Contains(b, want) {
			t.Errorf("lacks %s", want)
		}
	}
	for _, bad := range []string{"result=x", "method=x", "sort=x", "dir=up", "from=7.12.2026", "to=2026-13-01"} {
		if w := u.page("/documents?" + bad); w.Code != 422 || !strings.Contains(w.Body.String(), `role="alert"`) || strings.Contains(w.Body.String(), "<tbody>") {
			t.Errorf("%s: %d", bad, w.Code)
		}
		if w := u.page("/documents.csv?" + bad); w.Code != 422 {
			t.Errorf("csv %s: %d", bad, w.Code)
		}
	}
}

func TestDocumentsCSV(t *testing.T) {
	u := newDocumentsUI(t)
	const fileF = "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
	u.exec(`INSERT INTO files(file_id, first_seen, original_name, type, status, root, rel_path, issuer, last_seq) VALUES (?, '', '=HYPERLINK("x");1.pdf', 'pdf', 'blocked', 'inbox', 'f.pdf', '@Muster', 1)`, fileF)
	u.event(25, "2026-12-07T09:00:00.000Z", "file_detected", fileF, `{}`)
	w := u.page("/documents.csv?sort=name")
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
	if got := strings.Count(u.page("/documents.csv?q=musterwerk").Body.String(), "\r\n"); got != 2 {
		t.Errorf("filtered csv: %d lines", got)
	}
	if strings.Contains(u.page("/documents.csv?reveal=1").Body.String(), "•••• 3456") {
		t.Error("reveal=1")
	}
}
