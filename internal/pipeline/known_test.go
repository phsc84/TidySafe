package pipeline

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// What TidySafe concludes from the documents it knows (§10.8, §10.9, C42, C44), on an index that is written
// by hand.

// archived is a document of the archive as the index has it.
type archived struct {
	rel, method, category, issuer, date, dir, name, payment string
	account                                                 string // key of the own account
	text                                                    string // of the document
}

// knows puts documents into the index and returns their IDs. Later ones have been archived later.
func (r *running) knows(t *testing.T, docs ...archived) (ids []string) {
	t.Helper()
	var err error
	r.do(func() {
		n := 0
		if err = r.ix.DB().QueryRow(`SELECT COUNT(*) FROM files`).Scan(&n); err != nil {
			return
		}
		for i, a := range docs {
			id := fmt.Sprintf("%064x", n+i+1)
			ids = append(ids, id)
			if err = errors.Join(r.addKnown(id, n+i+1, a), r.addText(id, a.text)); err != nil {
				return
			}
		}
	})
	must(t, err)
	return ids
}

func (r *running) addKnown(id string, n int, a archived) error {
	_, err := r.ix.DB().Exec(`INSERT INTO files(file_id, first_seen, original_name, type, status, root, rel_path, method, category, issuer, issuer_text, doc_date,
		dir_pattern, name_pattern, payment, archived_seq, last_seq) VALUES (?, '', 'x.pdf', 'pdf', 'archived', 'archive_root', ?, NULLIF(?, ''), ?, ?, '', ?, ?, ?, ?, ?, 1)`,
		id, a.rel, a.method, a.category, a.issuer, a.date, a.dir, a.name, a.payment, n)
	if err == nil && a.account != "" {
		_, err = r.ix.DB().Exec(`INSERT INTO sender_keys(file_id, kind, hash) VALUES (?, 'account', ?)`, id, a.account)
	}
	return err
}

// addText puts the text of a document into the cache.
func (r *running) addText(id, text string) error {
	if text == "" {
		return nil
	}
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	zw.Write([]byte(text))
	return errors.Join(zw.Close(), os.MkdirAll(filepath.Dir(r.textFile(id)), 0o700), os.WriteFile(r.textFile(id), b.Bytes(), 0o600))
}

// TestKeepRecent: the newest reference comes first and counts for the lookback; of one day it is the one that
// was archived last. A document without a date is not dropped.
func TestKeepRecent(t *testing.T) {
	refs := func(days ...string) (out []reference) {
		for i, day := range days {
			out = append(out, reference{fileID: string(rune('a' + i)), docDate: day, archivedSeq: int64(i)})
		}
		return out
	}
	for _, c := range []struct {
		refs []reference
		want string
		date string // of the document
	}{
		{refs: refs("2026-11-01", "2026-11-01", "2024-10-01", "2024-10-02", ""), want: "bade"},
		{refs: refs("2024-10-01", "2026-11-15"), want: "b"},                                                                 // the month counts, not the day
		{refs: refs("2024-10-05", "2026-11"), want: "ba"},                                                                   //
		{refs: refs("", "", ""), want: "cba"},                                                                               // no date at all
		{refs: refs("2010-01-01", "2009-01-01", "2006-01-01"), want: "ab"},                                                  // relative to the newest, not to today
		{refs: refs("2026-01-01", "2026-03-01", "2026-02-01"), want: "bca"},                                                 //
		{refs: refs("2024-10-02", "2024-10-01", "2026-11-01"), want: "ca"},                                                  //
		{refs: refs("2026-11-01", "2024-09-30", "2026-10-31"), want: "ac"},                                                  //
		{refs: refs("2026-11-01", "2020-05-01", "2018-05-01", "2017-05-01", "2020-07-01"), want: "abc", date: "2020-06-01"}, // an old document: those of its own time, too (C256)
		{refs: refs("2026-11-01", "2020-05-01", "2018-05-01"), want: "abc", date: "2017-06-01"},
		{refs: refs("2026-11-01", "2020-05-01"), want: "a", date: "2026-11-01"},
	} {
		m := archiveMatcher{group: c.refs, date: c.date}
		m.latestFirst()
		m.keepRecent(760)
		got := ""
		for _, r := range m.group {
			got += r.fileID
		}
		if got != c.want {
			t.Errorf("%v: %s, want %s", c.refs, got, c.want)
		}
	}
}

// TestCategoryOfSimilar: the category of similar documents is taken only from what decides it.
func TestCategoryOfSimilar(t *testing.T) {
	d := newEnv(t).start()
	like := func(dir string, categories ...string) (out []precedent) {
		for _, c := range categories {
			out = append(out, precedent{dirPattern: dir, category: c})
		}
		return out
	}
	const own, strange = "Rechnungen/{year}", "Wohnen/Strom/{year}"
	for _, c := range []struct {
		name      string
		like, all []precedent
		want      string
	}{
		{"of a similar one", like(strange, "", "versicherung", "rechnung"), nil, "versicherung"},
		{"one the policy does not have", like(strange, "alt"), nil, ""},
		{"its own folder", like(own, ""), like(own, "steuern"), "rechnung"},
		{"others in the folder", like(strange, ""), append(like(strange, "", "steuern", "steuern", "alt"), like("Privat", "rechnung")...), "steuern"},
		{"others that differ", like(strange, ""), like(strange, "steuern", "rechnung"), ""},
		{"below its main folder", like("rechnungen/Strom/{year}", ""), nil, "rechnung"},
		{"below one of two", like("Bank/Karten", ""), nil, ""},
		{"nowhere", like("Privat", ""), like("Wohnen", "rechnung"), ""},
	} {
		if got := d.precedentCategory(c.like, c.all, "veranlagung"); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// TestCategoryInSharedFolder: several categories have one folder, and the document says which it is (C258).
func TestCategoryInSharedFolder(t *testing.T) {
	e := newEnv(t)
	e.setPolicy(`dir: "Versicherungen/{year}"`, `dir: "Steuern/{year}"`)
	e.writePolicy(e.src)
	d := e.start()
	const dir = "Steuern/{year}"
	others := []precedent{{dirPattern: dir, category: "versicherung"}}
	for _, c := range []struct{ name, similar, head, want string }{
		{"what the others in the folder are", "", "ein brief", ""},
		{"a signal term", "", "veranlagung 2025", "steuern"},
		{"signal terms of both", "", "veranlagung, police", ""},
		{"a term of a category with another folder", "", "rechnung", ""},
		{"of a similar one", "versicherung", "ein brief", "versicherung"},
		{"of a similar one, with a term of another category", "versicherung", "veranlagung 2025", "steuern"},
		{"of a similar one, with terms of both", "versicherung", "veranlagung, police", "versicherung"},
		{"of a similar one, with a term of another folder", "versicherung", "rechnung", "versicherung"},
		{"of a similar one that belongs elsewhere", "rechnung", "veranlagung 2025", "rechnung"},
	} {
		if got := d.precedentCategory([]precedent{{dirPattern: dir, category: c.similar}}, others, c.head); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// TestNearest: the most similar document decides the folder; in it, the newest of equally similar ones comes
// first (C259).
func TestNearest(t *testing.T) {
	doc := func(id, dir string, similarity, year int, evidence bool) precedent {
		pr := precedent{fileID: id, dirPattern: dir, similarity: similarity, evidence: evidence}
		if year > 0 {
			pr.date = dates.Date{Y: year, M: 12, D: 31}
		}
		return pr
	}
	of := func(id, dir string, similarity, contract int) precedent { // the document is of contract 1 (C264)
		pr := doc(id, dir, similarity, 2020, false)
		pr.contract, pr.other = fmt.Sprint(contract), contract != 1
		return pr
	}
	for _, c := range []struct {
		name string
		docs []precedent
		want string // the documents, then the other folders
	}{
		{"none", nil, " []"},
		{"the newest", []precedent{doc("a", "X", 936, 2023, false), doc("b", "X", 930, 2021, false), doc("c", "X", 910, 2024, false)}, "cab []"},
		{"50 below counts, 51 does not", []precedent{doc("a", "X", 900, 2023, false), doc("b", "X", 850, 2024, false), doc("c", "X", 849, 2025, false)}, "bac []"},
		{"without a date", []precedent{doc("a", "X", 900, 0, false), doc("b", "X", 890, 2020, false)}, "ba []"},
		{"too little in common", []precedent{doc("a", "X", 400, 2023, false), doc("b", "X", 399, 2024, false), doc("c", "X", 200, 2020, true), doc("d", "X", 199, 2025, true)}, "ac []"},
		{"a newer one in another folder", []precedent{doc("a", "X", 900, 2022, false), doc("b", "Y", 899, 2024, false), doc("c", "X", 890, 2023, false), doc("d", "Y", 700, 2024, false)}, "ca [Y]"},
		{"more than five", []precedent{doc("a", "X", 900, 2019, false), doc("b", "X", 900, 2020, false), doc("c", "X", 900, 2021, false), doc("d", "X", 900, 2022, false),
			doc("e", "X", 900, 2023, false), doc("f", "Y", 900, 2024, false), doc("g", "X", 860, 2025, false), doc("h", "X", 800, 2026, false)}, "gedcba []"},
		{"of the same contract", []precedent{of("a", "X", 900, 2), doc("b", "X", 890, 2022, false), of("c", "X", 700, 1)}, "bc []"},
		{"of the same contract in another folder", []precedent{of("a", "X", 900, 2), of("b", "Y", 760, 1)}, "b []"},
		{"another document of the same contract", []precedent{of("a", "X", 900, 2), of("b", "X", 880, 3), of("c", "Y", 740, 1)}, "ab [Y]"},
	} {
		like, dirs := nearest(c.docs)
		got := ""
		for _, pr := range like {
			got += pr.fileID
		}
		if got += fmt.Sprint(" ", dirs); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestNameOfSimilar(t *testing.T) {
	d := newEnv(t).start()
	like := func(names ...string) (out []precedent) {
		for i, n := range names {
			out = append(out, precedent{fileID: "none", name: n, date: dates.Date{Y: 2026, M: 1 + i, D: 15}})
		}
		return out
	}
	for want, names := range map[string][]string{
		"Strom {date}": {"Strom 2026-01-15", "Strom 2026-02-15"},
		"Gas {date}":   {"Strom 2026-01-15", "Gas 2026-02-15", "Gas 2026-03-15"},
		"":             {"Strom 2026-01-15", "Gas 2026-02-15"},
	} {
		if got := d.precedentName(like(names...), "rechnung", "Werk", "Wohnen/{year}", ""); got != want {
			t.Errorf("%v: %q, want %q", names, got, want)
		}
	}
	other := like("Gaswerk 2026-01-15", "Gaswerk 2026-02-15") // of a sender TidySafe knows (C209)
	for i := range other {
		other[i].issuer = "Gaswerk"
	}
	if got := d.precedentName(other, "rechnung", "Werk", "Wohnen/{year}", ""); got != "{issuer} {date}" {
		t.Errorf("the name of another sender: %q", got)
	}
	mine, others := like("Strom Anna 2026-01-15"), like("Strom Berta 2026-01-15", "Strom Berta 2026-02-15") // contracts (C264)
	mine[0].contract, mine[0].equal = "1", true
	for i := range others {
		others[i].contract, others[i].other = "2", true
	}
	for want, docs := range map[string][]precedent{"": others, "Strom Anna {date}": append(slices.Clone(others), mine...)} {
		if got := d.precedentName(docs, "rechnung", "Werk", "Wohnen/{year}", ""); got != want {
			t.Errorf("of several contracts: %q, want %q", got, want)
		}
	}
	if got := d.precedentName(append(slices.Clone(mine), precedent{fileID: "none", name: "Gas 2026-02-15", equal: true}), "rechnung", "Werk", "Wohnen", ""); got != "" {
		t.Errorf("as similar as another one: %q", got)
	}
	for _, c := range []struct { // without a date (C260); "folder/name", the newest first, "~" = less similar
		name, dir, docs, want string
	}{
		{"one folder", "Wohnen/{year}", "2025/Vertrag 2025/Vertrag", ""},
		{"only one", "Wohnen/{year}", "2025/Vertrag", ""},
		{"two folders", "Wohnen/{year}", "2025/10_Vertrag 2024/10_Vertrag", "10_Vertrag"},
		{"another name before", "Wohnen/{year}", "2025/10_Vertrag 2024/10_Vertrag 2023/Alt 2023/Neu", "10_Vertrag"},
		{"a new name", "Wohnen/{year}", "2025/Neu 2024/Vertrag 2023/Vertrag", ""},
		{"one for each person", "Wohnen/{year}", "2025/Kasse_Anna 2025/Kasse_Berta 2024/Kasse_Anna 2024/Kasse_Berta", ""},
		{"one for each person in the year before", "Wohnen/{year}", "2025/Kasse_Anna 2024/Kasse_Anna 2024/Kasse_Berta", ""},
		{"less similar ones", "Wohnen/{year}", "2025/Vertrag 2024/~Vertrag", ""},
		{"less similar ones beside", "Wohnen/{year}", "2025/Vertrag 2024/Vertrag 2025/~Brief", "Vertrag"},
		{"the proposed folder has no year", "Wohnen", "2025/Vertrag 2024/Vertrag", ""},
		{"with a number this document does not have", "Wohnen/{year}", "2025/Police-4711222 2024/Police-4711222", ""},
		{"with a period", "Wohnen/{year}", "2025/2023-12_bis_2024-01 2024/2023-12_bis_2024-01", ""},
	} {
		var docs []precedent
		for _, f := range strings.Fields(c.docs) {
			dir, name, _ := strings.Cut(f, "/")
			docs = append(docs, precedent{fileID: "none", dir: dir, name: strings.TrimPrefix(name, "~"), equal: !strings.HasPrefix(name, "~")})
		}
		if got := d.precedentName(docs, "rechnung", "Werk", c.dir, "Werk Brief 99"); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// TestSchemeOfSimilar: with the category known, folder and name are those of the account, of the category, or
// of the similar documents.
func TestSchemeOfSimilar(t *testing.T) {
	_, d := bankEnv(t)
	ids := d.knows(t,
		archived{rel: "Bank/A/1.pdf", method: "user", category: "kontoauszug", issuer: "Bank", date: "2026-10-01", dir: "Bank/A", name: "A {date}", account: "k1"},
		archived{rel: "Bank/B/1.pdf", method: "user", category: "kontoauszug", issuer: "Bank", date: "2026-11-01", dir: "Bank/B", name: "B {date}", account: "k2"},
		archived{rel: "Eingang/1.pdf", account: "k1"}, archived{rel: "Eingang/2.pdf", account: "k3"})
	similar := []precedent{{fileID: ids[0], name: "Strom 2026-01-15", date: dates.Date{Y: 2026, M: 1, D: 15}},
		{fileID: ids[1], name: "Strom 2026-02-15", date: dates.Date{Y: 2026, M: 2, D: 15}}}
	for _, c := range []struct {
		name, file, category, dir, scheme string
		wantDir, wantName                 string
	}{
		{"of the account", ids[2], "kontoauszug", "Bank/X", "", "Bank/A", "A {date}"},
		{"of an account without documents", ids[3], "kontoauszug", "Bank/X", "", "", ""}, // C208
		{"the category's own folder", ids[2], "rechnung", "Rechnungen/{year}", "", "", "Strom {date}"},
		{"another folder", ids[2], "rechnung", "Wohnen/{year}", "", "Wohnen/{year}", "Strom {date}"},
		{"a name that is known", ids[2], "rechnung", "Wohnen/{year}", "Meins {date}", "Wohnen/{year}", "Meins {date}"},
		{"no category", ids[2], "", "Rechnungen/{year}", "", "Rechnungen/{year}", ""},
	} {
		s := &study{fileID: c.file, name: "scan.pdf"}
		var got *decide.Proposal
		d.do(func() {
			got = d.finishPrecedent(s, &foundPrecedent{like: similar, similarity: 700,
				Proposal: decide.Proposal{Method: "precedent", Category: c.category, DirPattern: c.dir, NamePattern: c.scheme}}, nil)
		})
		if got.DirPattern != c.wantDir || got.NamePattern != c.wantName {
			t.Errorf("%s: %q %q, want %q %q", c.name, got.DirPattern, got.NamePattern, c.wantDir, c.wantName)
		}
		if f := s.found; len(f) != 1 || *f[0].DirPattern != c.wantDir || *f[0].NamePattern != c.wantName || *f[0].RefFileID != ids[0] || len(f[0].ByPrecedent.RefFileIDs) != 2 {
			t.Errorf("%s: the audit trail says %+v", c.name, f)
		}
	}
}

// TestSimilarDocuments: what is compared, and what counts as evidence.
func TestSimilarDocuments(t *testing.T) {
	d := newEnv(t).start()
	const bill = "Musterstrom Genossenschaft Stromabrechnung Verbrauch Hochtarif Niedertarif Netznutzung www.musterstrom.example"
	ids := d.knows(t,
		archived{rel: "Strom/2026/a 2026-01-15.pdf", text: bill},
		archived{rel: "Strom/2026/b 2026-02-15.pdf", text: "Reise Hotel Abflug www.musterstrom.example", method: "user"},
		archived{rel: "Strom/2026/c.pdf", text: "Reise Hotel Abflug Meer"},
		archived{rel: "Strom/2026/d.pdf", text: bill, method: "llm_auto"},
		archived{rel: "Strom/2026/e.pdf"},
		archived{rel: "Strom/2026 [alt]/f.pdf", text: bill}, // no name for a folder (§11.1)
	)
	var got []precedent
	d.do(func() {
		var err error
		got, err = d.similarDocs(strings.Repeat("f", 64), extract.Facts{Text: bill, TextHead: bill})
		must(t, err)
	})
	if len(got) != 3 || got[0].fileID != ids[0] || got[0].similarity != 1000 || !got[0].evidence || got[0].dirPattern != "Strom/{year}" || got[0].name != "a 2026-01-15" {
		t.Fatalf("%+v", got)
	}
	for _, pr := range got[1:] {
		if pr.evidence != (pr.fileID == ids[1]) || pr.similarity >= minSimilarity {
			t.Errorf("%+v", pr)
		}
	}
	d.do(func() {
		if got, _ := d.similarDocs(ids[0], extract.Facts{Text: bill, TextHead: bill}); len(got) != 2 {
			t.Errorf("compared with itself: %+v", got)
		}
	})
}

// TestSeveralSenders: an IBAN that several senders share says only what is the same for all.
func TestSeveralSenders(t *testing.T) {
	_, d := bankEnv(t)
	group := func(categories ...string) (out []reference) {
		for i, c := range categories {
			out = append(out, reference{issuer: fmt.Sprint("Sender ", i), category: c})
		}
		return out
	}
	for _, c := range []struct {
		refs []reference
		want string
	}{{group("rechnung", "rechnung"), "rechnung"}, {group("rechnung", "steuern"), ""}, {group("kontoauszug", "kontoauszug"), ""}} {
		s := &study{name: "scan.pdf"}
		got := d.severalSenders(s, "iban", c.refs, []string{"a", "b"})
		if (got == nil) != (c.want == "") || len(s.found) != 0 != (got != nil) {
			t.Errorf("%v: %+v, noted %d", c.refs, got, len(s.found))
		}
		if got != nil && (got.Category != c.want || got.Issuer != "" || !slices.Equal(got.Issuers, []string{"a", "b"})) {
			t.Errorf("%+v", got)
		}
	}
	latest := func(issuers ...string) (out []reference) {
		for _, i := range issuers {
			out = append(out, reference{issuer: i})
		}
		return out
	}
	if n := len(latestSender(latest("A", "A", "A", "B", "A"), "")); n != 4 {
		t.Errorf("the latest three agree: %d references", n)
	}
	for _, refs := range [][]reference{latest("A", "A"), latest("A", "A", "B", "A")} {
		if got := latestSender(refs, ""); got != nil {
			t.Errorf("%v: %v", refs, got)
		}
	}
}

// paymentsEnv has invoices that are named by how they were paid.
func paymentsEnv(t *testing.T, contracts ...string) *running {
	e := newEnv(t)
	for _, c := range contracts {
		e.setPolicy("contracts: {}", c)
	}
	e.setPolicy("payments: {}", "payments: {Hausbank: bank, Karte: card, Zweitkarte: card}")
	e.setPolicy(`  document:  "{date}_{issuer}_{label}"`, "  document:  \"{date}_{issuer}_{label}\"\n  paid: \"{sender}_{date}_{payment}\"")
	e.setPolicy("    dir: \"Rechnungen/{year}\"\n    template: document", "    dir: \"Rechnungen/{year}\"\n    template: paid")
	e.writePolicy(e.src)
	return e.start()
}

// TestUsualPayment: how a sender is paid is known from three invoices that agree, and for a card the day, too.
func TestUsualPayment(t *testing.T) {
	d := paymentsEnv(t)
	n := 0
	bills := func(sender string, methods ...string) {
		for i, m := range methods {
			n++
			day := fmt.Sprintf("%02d.%02d.2026", 3, 10-i)
			text, date := "Rechnungsdatum: "+day, fmt.Sprintf("2026-%02d-03", 10-i)
			switch sender {
			case "Faellig":
				text = "Rechnungsdatum: 01.01.2026\nZahlbar bis " + day
			case "Anders":
				date = fmt.Sprintf("2026-%02d-20", 10-i)
			}
			d.knows(t, archived{rel: fmt.Sprintf("Rechnungen/2026/%d.pdf", n), method: "user", category: "rechnung", issuer: sender, date: date, payment: m, text: text})
		}
	}
	bills("Bank", "Hausbank", "Hausbank", "Hausbank", "Karte")
	bills("Karte", "Karte", "Karte", "Karte")
	bills("Faellig", "Karte", "Karte", "Karte")
	bills("Anders", "Karte", "Karte", "Karte")
	bills("Zwei", "Karte", "Karte")
	bills("Gemischt", "Karte", "Karte", "Zweitkarte")
	bills("Neulich", "Zweitkarte", "Karte", "Karte")
	bills("Mitte", "Karte", "Zweitkarte", "Karte")
	bills("Unbekannt", "Bar", "Bar", "Bar")
	w := dates.Window{Today: dates.Date{Y: 2026, M: 12, D: 7}, PastYears: 20, FutureDays: 31}
	usual := map[string]string{}
	for sender, want := range map[string]string{"Bank": "Hausbank/", "Karte": "Karte/" + decide.PrintedInvoice, "Faellig": "Karte/" + decide.PrintedDue,
		"Anders": "Karte/", "Zwei": "/", "Gemischt": "/", "Neulich": "/", "Mitte": "/", "Unbekannt": "/", "Niemand": "/"} {
		var got *decide.Payment
		d.do(func() { got = d.payment("rechnung", sender, "", w) })
		if got == nil || got.Method+"/"+got.DateFrom != want {
			t.Errorf("%s: %+v, want %s", sender, got, want)
		}
		if m, _, _ := strings.Cut(want, "/"); m != "" {
			usual[FoldIssuer(sender)] = m
		}
	}
	d.do(func() {
		if got := d.payment("steuern", "Bank", "", w); got != nil {
			t.Errorf("a category without payments: %+v", got)
		}
		got, err := UsualPayments(d.ix.DB(), d.cfg.Policy)
		if err != nil || fmt.Sprint(got) != fmt.Sprint(usual) {
			t.Errorf("for the page: %v %v, want %v", got, err, usual)
		}
	})
}

// TestLearnFromMove: what a move or a new name in the archive teaches.
func TestLearnFromMove(t *testing.T) {
	d := paymentsEnv(t)
	ids := d.knows(t,
		archived{rel: "Versicherungen/2026/2026-10-01_Muster_Versicherung.pdf", method: "user", category: "versicherung", issuer: "Muster", date: "2026-10-01", dir: "Alt/{year}", name: "Alt {date}"},
		archived{rel: "Rechnungen/2026/Laden_2026-10-01_Karte.pdf", method: "user", category: "rechnung", issuer: "Laden", date: "2026-10-01"},
		archived{rel: "Privat/x.pdf"},
		archived{rel: "Privat/y.pdf", method: "user", category: "versicherung", issuer: "Muster"},
		archived{rel: "Privat/z.pdf", method: "user", category: "versicherung", date: "2026-10-01"})
	from := map[string]string{ids[0]: "Versicherungen/2026/2026-10-01_Muster_Versicherung.pdf", ids[1]: "Rechnungen/2026/Laden_2026-10-01_Karte.pdf",
		ids[2]: "Privat/x.pdf", ids[3]: "Privat/y.pdf", ids[4]: "Privat/z.pdf"}
	for _, c := range []struct{ name, id, method, to, want string }{
		{"another folder", ids[0], "user", "Wohnen/2026/2026-10-01_Muster_Versicherung.pdf", "versicherung Wohnen/{year} | Alt {date}"},
		{"the folder of another category", ids[0], "user", "Steuern/2026/2026-10-01_Muster_Versicherung.pdf", "steuern  | Alt {date}"},
		{"its own folder of another year", ids[0], "user", "Versicherungen/2025/2026-10-01_Muster_Versicherung.pdf", "versicherung  | Alt {date}"},
		{"another name", ids[0], "user", "Versicherungen/2026/Police 2026-10-01.pdf", "versicherung Alt/{year} | Police {date}"},
		{"the usual name", ids[0], "user", "Versicherungen/2026/2026-10-01_Muster_Versicherung.PDF", "versicherung Alt/{year} | Alt {date}"},
		{"a folder with a name that TidySafe could not give", ids[0], "user", "Wohnen [alt]/2026-10-01_Muster_Versicherung.pdf", "versicherung  | Alt {date}"},
		{"an invoice paid otherwise", ids[1], "user", "Rechnungen/2026/Laden AG_2026-10-05_Hausbank.pdf", "rechnung  |  Laden AG 2026-10-05 Hausbank"},
		{"an invoice with another name", ids[1], "user", "Rechnungen/2026/Quittung 2026-10-01.pdf", "rechnung  | Quittung {date}"},
		{"only tracked", ids[2], "", "Wohnen/x.pdf", ""},
		{"without a date", ids[3], "user", "Wohnen/y.pdf", ""},
		{"without a sender", ids[4], "user", "Wohnen/z.pdf", ""},
	} {
		got := ""
		d.do(func() {
			l, err := d.learnFromMove(syncMove{entry: knownFile{fileID: c.id, path: from[c.id], method: c.method}, to: archiveFile{rel: c.to}})
			must(t, err)
			if l == nil {
				return
			}
			got = l.CategoryAfter + " " + l.DirPattern + " | " + l.NamePattern
			if l.Issuer != nil {
				got += " " + *l.Issuer + " " + *l.Date + " " + *l.Payment
			}
		})
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// TestSelfTestOutcomes: a document that would come to the user is told apart by the folder that is proposed,
// what cannot be read is counted, and the test goes on where it stopped.
func TestSelfTestOutcomes(t *testing.T) {
	e := newEnv(t)
	d := e.startProcessing(t, func(o *Options) { o.IndexSlice = -1 }) // one file per call
	powerArchive(e)
	e.archive("Ferienhaus/Strom 2026-04.pdf", powerBill("15.04.2026"))
	for i := range 5 {
		day := fmt.Sprintf("%02d.03.20%02d", i+1, 20+i)
		e.archive(fmt.Sprintf("Versicherungen/20%02d/20%02d-03-%02d_Muster-Co-AG_Versicherung.pdf", 20+i, 20+i, i+1), docgen.TextPDF("Muster & Co. AG\nPolice\nDatum: "+day))
	}
	for next, done := "", false; !done; done = next == "" {
		next = d.mustIndex(t, control.IndexArchiveArgs{After: next}).Next
	}
	lost := d.queryStr(t, `SELECT file_id FROM files WHERE rel_path LIKE 'Privat/%'`)
	must(t, os.Remove(d.textFile(lost)))
	sum, calls := EvalArchiveResult{Outcomes: map[string]int{}}, 0
	known := map[string]int{}
	for after := ""; ; calls++ {
		e.clk.Advance(time.Second)
		got := d.evalArchive(t, control.EvalArchiveArgs{After: after})
		sum.Documents, sum.NotReadable = sum.Documents+got.Documents, sum.NotReadable+got.NotReadable
		for k, n := range got.Outcomes {
			sum.Outcomes[k] += n
		}
		for k, m := range got.ByKnown {
			for _, n := range m {
				known[k] += n
			}
		}
		if after = got.Next; after == "" || calls > 50 {
			break
		}
	}
	if want := fmt.Sprint(map[string]int{EvalFiledSame: 4, EvalReviewNone: 2, EvalReviewSame: 2, EvalReviewElse: 1}); sum.Documents != 9 || sum.NotReadable != 1 || fmt.Sprint(sum.Outcomes) != want {
		t.Errorf("%+v, want %s", sum, want)
	}
	if want := fmt.Sprint(map[string]int{EvalNone: 1, EvalFew: 2, EvalMany: 2, EvalSenderOpen: 4}); fmt.Sprint(known) != want {
		t.Errorf("senders %v, want %s", known, want)
	}
	if calls != 9 { // one for each document
		t.Errorf("%d calls after the first", calls)
	}
}

// TestRenamedInvoiceInTheFuture: a slip of the pen in the payment date does not make an invoice the sender's
// latest one for years (§12.7, C206).
func TestRenamedInvoiceInTheFuture(t *testing.T) {
	d := paymentsEnv(t)
	const from = "Rechnungen/2026/Laden_2026-10-01_Karte.pdf"
	id := d.knows(t, archived{rel: from, method: "user", category: "rechnung", issuer: "Laden", date: "2026-10-01"})[0]
	for to, want := range map[string]string{"Laden_2062-10-01_Hausbank": "", "Laden_2026-10-02_Hausbank": "2026-10-02"} {
		d.do(func() {
			l, err := d.learnFromMove(syncMove{entry: knownFile{fileID: id, path: from, method: "user"}, to: archiveFile{rel: "Rechnungen/2026/" + to + ".pdf"}})
			must(t, err)
			got := ""
			if l.Date != nil {
				got = *l.Date
			}
			if got != want || *l.Payment != "Hausbank" || *l.Issuer != "Laden" {
				t.Errorf("%s: %q %q %q, want the date %q", to, *l.Issuer, got, *l.Payment, want)
			}
		})
	}
}
