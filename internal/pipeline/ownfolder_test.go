package pipeline

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/journal/event"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// Folders by own account and client (M2.11b, §10.8, C42).

func TestContainsNumber(t *testing.T) {
	for text, want := range map[string]bool{
		"Kundennummer 0012345":         true,
		"Kundennummer 001.23-45 Seite": true,
		"0012345.020 CHF":              true, // a part of the client's number range
		"Kundennummer:0012345":         true,
		"10012345":                     false,
		"00123456":                     false,
		"A0012345":                     false,
		"7.0012345":                    false,
		"12345":                        false, // as printed, with the zeros
		"":                             false,
	} {
		if got := containsNumber(text, "001.2345"); got != want {
			t.Errorf("%q: %v", text, got)
		}
	}
}

const bankRules = `version: 1
rules:
  - id: r-0001
    enabled: true
    priority: 100
    match: { all: [ { field: text_head, contains: "Musterbank" }, { field: text_head, contains: "Kontoauszug" } ] }
    set: { category: kontoauszug, issuer: Musterbank }
    meta: { created_at: 2026-12-03T09:12:44Z, created_by: manual, origin: "" }
  - id: r-0002
    enabled: true
    priority: 100
    match: { all: [ { field: text_head, contains: "Musterbank" }, { field: text_head, contains: "Steuerauszug" } ] }
    set: { category: bankausweis, issuer: Musterbank }
    meta: { created_at: 2026-12-03T09:12:44Z, created_by: manual, origin: "" }
`

func bankStatement(iban, date string) []byte {
	return docgen.TextPDF("Musterbank\nKontoauszug\nIBAN " + iban + "\nDatum: " + date)
}

func certificate(client, date string) []byte {
	return docgen.TextPDF("Musterbank\nSteuerauszug\nKundennummer " + client + "\nDatum: " + date)
}

const (
	ibanA   = "LI78 9999 9000 0001 2345 6"
	ibanB   = "LI21 9999 9000 0007 7700 1"
	folderA = "Bank/Bank - Muster/Anna - 001 - CHF Konto"
	folderB = "Bank/Bank - Muster/Bruno - 002 - CHF Konto"
	taxAnna = "Bank/Bank - Muster/Anna - - Steuerausweis"
)

func bankEnv(t *testing.T) (*env, *running) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	e.setPolicy(`  "LI7899999000000123456": Privat`, "  \"LI7899999000000123456\": Anna\n  \"LI2199999000000777001\": Bruno")
	e.setPolicy("clients: {}", `clients: {"0012345": Anna, "0067890": Bruno}`)
	e.setPolicy("    dir: \"Bank/Kontoauszuege/{year}\"\n", "    dir: \"Bank/Kontoauszuege/{year}\"\n    separate_by: account\n")
	e.setPolicy("  rechnung:\n    dir:", "  bankausweis:\n    dir: \"Bank/Ausweise/{year}\"\n    template: document\n    label: Steuerausweis\n"+
		"    description: Bank tax certificates\n    precedence: 5\n    separate_by: client\n  rechnung:\n    dir:")
	if err := os.WriteFile(filepath.Join(e.root, "rules", RulesFile), []byte(bankRules), 0o640); err != nil {
		t.Fatal(err)
	}
	return e, e.startProcessing(t)
}

func TestFoldersByAccountAndClient(t *testing.T) {
	e, d := bankEnv(t)
	put := func(name string, doc []byte, filed, review int) {
		t.Helper()
		e.inbox(name, doc)
		if r := d.settle(t, e); r.Counts.Filed != filed || r.Counts.Review != review || r.Counts.Errors != 0 {
			t.Fatalf("%s: %+v", name, r)
		}
	}
	// teach files the newest review item once into its folder.
	teach := func(category, date, dir string) {
		t.Helper()
		its := d.items(t)
		it := its[len(its)-1]
		if it.reason != "new_account" {
			t.Fatalf("reason %s", it.reason)
		}
		v := &ResolveValues{Category: category, Issuer: "Musterbank", Date: date, LearnScheme: true}
		for _, action := range []string{ActionApprove, ActionFile} { // never into the category's folder
			_, err := d.resolve(t, it.id, action, v, it.version)
			var fe FieldErrors
			if !errors.As(err, &fe) || fe["dir"] == "" {
				t.Fatalf("%s without a folder: %v", action, err)
			}
		}
		v.Dir = dir
		if _, err := d.resolve(t, it.id, ActionFile, v, it.version); err != nil {
			t.Fatal(err)
		}
	}
	in := func(dir string, n int) {
		t.Helper()
		if got := e.files("archive/" + dir); len(got) != n {
			t.Errorf("%s: %v, want %d files", dir, got, n)
		}
	}

	put("a1.pdf", bankStatement(ibanA, "31.08.2026"), 0, 1)
	teach("kontoauszug", "2026-08-31", folderA)
	put("b1.pdf", bankStatement(ibanB, "31.08.2026"), 0, 1) // known bank, unknown account
	teach("kontoauszug", "2026-08-31", folderB)
	put("a2.pdf", bankStatement(ibanA, "30.09.2026"), 1, 0)
	put("b2.pdf", bankStatement(ibanB, "30.09.2026"), 1, 0)
	put("a3.pdf", bankStatement(ibanA, "31.10.2026"), 1, 0) // alternating: not the folder of the last statement
	in(folderA, 3)
	in(folderB, 2)

	put("t1.pdf", certificate("0012345", "31.10.2026"), 0, 1) // the account's folder does not count for certificates
	teach("bankausweis", "2026-10-31", taxAnna)
	put("t2.pdf", certificate("001 2345", "15.11.2026"), 1, 0)
	in(taxAnna, 2)
	put("t3.pdf", certificate("0067890", "15.11.2026"), 0, 1)             // another client
	put("t4.pdf", certificate("0012345 und 0067890", "15.11.2026"), 0, 1) // two clients
	put("t5.pdf", certificate("unbekannt", "15.11.2026"), 0, 1)           // none
	put("a4.pdf", bankStatement(ibanA+" und "+ibanB, "15.11.2026"), 0, 1) // two own accounts
	for _, it := range d.items(t)[3:] {
		if it.reason != "new_account" {
			t.Errorf("%s: %s", it.id, it.reason)
		}
	}
	in(folderA, 3)
	in(taxAnna, 2)
	if got := e.files("archive/Bank/Kontoauszuege"); len(got) != 0 {
		t.Errorf("filed into the category's folder: %v", got)
	}

	if n := d.queryInt(t, `SELECT COUNT(*) FROM files WHERE dir_pattern <> '' AND category = 'kontoauszug' AND status = 'archived'`); n != 5 {
		t.Errorf("filed statements keep their account's scheme: %d", n)
	}

	// No account or client number in the journal or index (§10.8), and reindex gives the same.
	for _, r := range e.events() {
		s := strings.ReplaceAll(fmt.Sprint(r.Data), " ", "")
		if strings.Contains(s, "LI7899999") || strings.Contains(s, "0012345") && r.Event == "extraction_done" {
			t.Errorf("%s contains a number: %s", r.Event, s)
		}
	}
	keys := `SELECT COUNT(DISTINCT kind || hash) FROM sender_keys WHERE kind IN ('account', 'client')`
	before := d.queryInt(t, keys)
	if before != 4 {
		t.Errorf("keys: %d", before)
	}
	if _, err := d.cmd(t, "reindex"); err != nil || d.queryInt(t, keys) != before {
		t.Errorf("reindex: %v", err)
	}
	// The keys follow a changed policy with --rekey.
	if r := d.mustIndex(t, control.IndexArchiveArgs{Rekey: true}); r.Rekeyed != 0 {
		t.Errorf("rekey without a change: %+v", r)
	}
}

// An archive that is only tracked: the statement of an account nobody has filed yet looks like those of
// another account. Their folder must not become its own (C208).
func TestNoFolderOfAnotherAccount(t *testing.T) {
	for _, category := range []string{"", "kontoauszug"} { // open, or known from a similar document
		t.Run("category "+category, func(t *testing.T) {
			e, d := bankEnv(t)
			d.stop()
			os.WriteFile(filepath.Join(e.root, "rules", RulesFile), []byte("version: 1\nrules: []\n"), 0o640)
			d = e.start(func(o *Options) { o.SkipChecks = true; o.Self = os.Args[0] })
			for _, month := range []string{"06", "07"} {
				e.archive(folderA+"/Auszug 2026-"+month+".pdf", bankStatement(ibanA, "30."+month+".2026"))
			}
			d.mustIndex(t, control.IndexArchiveArgs{})
			if category != "" { // references of a sender this statement does not match
				d.do(func() { d.ix.DB().Exec("UPDATE files SET method = 'user', issuer = 'Andere', category = ?", category) })
			}

			d.next(t, e, "b1.pdf", bankStatement(ibanB, "31.08.2026"))
			if reason, dir := d.proposed(t); reason != "like_archived" || category != "" && dir != "" {
				t.Errorf("proposal: %s %q", reason, dir)
			}
			it := d.lastItem(t)
			v := &ResolveValues{Category: "kontoauszug", Issuer: "Musterbank", Date: "2026-08-31", LearnScheme: true}
			_, err := d.resolve(t, it.id, ActionFile, v, it.version)
			var fe FieldErrors
			if !errors.As(err, &fe) || fe["dir"] == "" {
				t.Errorf("filed without a folder: %v", err)
			} else {
				v.Dir = folderB
				d.fileLast(t, v)
			}
			// Now the account is known: filed, or asked with its own folder if the sender is not certain.
			if r := d.next(t, e, "b2.pdf", bankStatement(ibanB, "30.09.2026")); r.Counts.Filed == 0 {
				if _, dir := d.proposed(t); dir != folderB {
					t.Errorf("folder of the next one: %q", dir)
				}
				d.fileLast(t, &ResolveValues{Category: "kontoauszug", Issuer: "Musterbank", Date: "2026-09-30"}) // the sender is open
			}
			if a, b := e.files("archive/"+folderA), e.files("archive/"+folderB); len(a) != 2 || len(b) != 2 {
				t.Errorf("folder of the other account: %v, its own: %v", a, b)
			}
		})
	}
}

// Without rules, the archive match recognizes the bank, and the account decides the folder.
func TestOwnFolderByArchiveMatch(t *testing.T) {
	e, d := bankEnv(t)
	d.stop()
	os.WriteFile(filepath.Join(e.root, "rules", RulesFile), []byte("version: 1\nrules: []\n"), 0o640)
	d = e.start(func(o *Options) { o.SkipChecks = true; o.Self = os.Args[0] })
	file := func(i int, name string, doc []byte, reason, dir, date string) {
		t.Helper()
		e.inbox(name, doc)
		d.settle(t, e)
		it := d.items(t)[i]
		if it.reason != reason {
			t.Fatalf("%s: reason %s, want %s", name, it.reason, reason)
		}
		if _, err := d.resolve(t, it.id, ActionFile, &ResolveValues{Category: "kontoauszug", Issuer: "Musterbank", Date: date, Dir: dir, LearnScheme: true}, 1); err != nil {
			t.Fatal(err)
		}
	}
	file(0, "a1.pdf", bankStatement(ibanA, "31.08.2026"), "no_rule", folderA, "2026-08-31")
	file(1, "b1.pdf", bankStatement(ibanB, "31.08.2026"), "new_account", folderB, "2026-08-31")
	for i := range 2 {
		e.inbox(fmt.Sprintf("a%d.pdf", i+2), bankStatement(ibanA, fmt.Sprintf("%d.09.2026", 28+i)))
		e.inbox(fmt.Sprintf("b%d.pdf", i+2), bankStatement(ibanB, fmt.Sprintf("%d.09.2026", 28+i)))
	}
	if r := d.settle(t, e); r.Counts.Filed != 4 {
		t.Fatalf("%+v", r)
	}
	if a, b := e.files("archive/"+folderA), e.files("archive/"+folderB); len(a) != 3 || len(b) != 3 {
		t.Errorf("folders: %v %v", a, b)
	}

	// Undo and file again: the document goes back where it was.
	var id string
	d.ix.DB().QueryRow(`SELECT file_id FROM files WHERE rel_path LIKE ? ORDER BY doc_date DESC LIMIT 1`, folderB+"/%").Scan(&id)
	if _, err := d.undo(t, id); err != nil {
		t.Fatal(err)
	}
	it := d.items(t)[2]
	if res, err := d.resolve(t, it.id, ActionApprove, nil, it.version); err != nil || !strings.HasPrefix(res.Target, folderB+"/") {
		t.Errorf("approve after undo: %+v %v", res, err)
	}
}

// The statement of an own account that the policy does not have yet can show a transfer to one it has. It is
// not a statement of that account (§10.8, C212), and nothing learned from it counts for that account.
func TestStatementOfUnlistedAccount(t *testing.T) {
	const unlisted = "CH12 9999 9000 0006 5432 1"
	e, d := bankEnv(t)
	teach := func(date, dir string) {
		t.Helper()
		its := d.items(t)
		it := its[len(its)-1]
		if _, err := d.resolve(t, it.id, ActionFile, &ResolveValues{Category: "kontoauszug", Issuer: "Musterbank", Date: date, Dir: dir, LearnScheme: true}, it.version); err != nil {
			t.Fatal(err)
		}
	}
	d.next(t, e, "a1.pdf", bankStatement(ibanA, "30.09.2026"))
	teach("2026-09-30", folderA)
	other := docgen.TextPDF("Musterbank\nKontoauszug\nIBAN " + unlisted + "\nDatum: 31.10.2026\nÜbertrag von " + ibanA)
	if r := d.next(t, e, "c1.pdf", other); r.Counts.Filed != 0 || r.Counts.Review != 1 {
		t.Fatalf("filed as a statement of the other account: %v", e.files("archive"))
	}
	teach("2026-10-31", folderB)

	// The same document read by an older version, which took it for one of the known account: the first scan
	// after a start puts that right, once.
	const keys = "SELECT COUNT(*) FROM sender_keys WHERE kind = 'account'"
	if n := d.queryInt(t, keys); n != 1 {
		t.Fatalf("keys of own accounts: %d, want that of the first statement only", n)
	}
	d.do(func() {
		id := one[string](d.Daemon, "SELECT file_id FROM files WHERE original_name = 'c1.pdf'")
		hash := one[string](d.Daemon, "SELECT hash FROM sender_keys WHERE kind = 'account'")
		if _, err := d.appendEvent(id, event.KeysRenewed{SenderKeys: []event.SenderKey{{Kind: "account", Hash: hash}}}); err != nil {
			t.Error(err)
		}
	})
	if n := d.queryInt(t, keys); n != 2 {
		t.Fatalf("the key of the older version is not there: %d", n)
	}
	const read = "SELECT COUNT(*) FROM events WHERE event = 'extraction_done'"
	before := d.queryInt(t, read)
	for range 2 {
		d.stop()
		d = e.startProcessing(t)
		d.settle(t, e)
		if n, r := d.queryInt(t, keys), d.queryInt(t, read); n != 1 || r != before+1 {
			t.Fatalf("after a start: %d keys of own accounts, %d records more", n, r-before)
		}
	}
	if r := d.next(t, e, "a2.pdf", bankStatement(ibanA, "30.11.2026")); r.Counts.Filed != 1 {
		t.Fatalf("the known account is no longer recognized: %+v", r.Counts)
	}
	if got := strings.Join(e.files("archive"), "\n"); !strings.Contains(got, folderA+"/2026-11-30") {
		t.Errorf("filed into the folder of the unlisted account:\n%s", got)
	}
}

// A certificate and its appendix of the same day are in different folders: nothing says where the next one
// belongs, so TidySafe asks, once (C213).
func TestLatestInDifferentFolders(t *testing.T) {
	const own, other = "Bank/Bank - Muster/Anna - Steuerausweis", "Bank/Bank - Muster/Anna - 001 - Hypothek"
	e, d := bankEnv(t)
	put := func(name, client, date string) {
		t.Helper()
		if r := d.next(t, e, name, certificate(client, date)); r.Counts.Review != 1 {
			t.Fatalf("%s: %+v %v", name, r.Counts, e.files("archive"))
		}
	}
	file := func(n int, date, dir string) {
		t.Helper()
		it := d.items(t)[n]
		if it.reason != "new_account" {
			t.Errorf("reason %s", it.reason)
		}
		if _, err := d.resolve(t, it.id, ActionFile, &ResolveValues{Category: "bankausweis", Issuer: "Musterbank", Date: date, Dir: dir, LearnScheme: true}, it.version); err != nil {
			t.Fatal(err)
		}
	}
	put("t1.pdf", "0012345", "31.10.2025")
	put("t2.pdf", "0012345 Anhang", "31.10.2025")
	file(0, "2025-10-31", own)
	file(1, "2025-10-31", other)
	put("t3.pdf", "0012345", "31.10.2026")
	file(2, "2026-10-31", own)
	if r := d.next(t, e, "t4.pdf", certificate("0012345", "15.11.2026")); r.Counts.Filed != 1 {
		t.Errorf("the folder is clear again: %+v", r.Counts)
	}
}

// TestNamesOfOneClient: the certificates of a client are in one folder, and their names say what they are.
// The next one does not get a name that went to and fro (C217); an appendix of the same day counts less than the
// usual name.
func TestNamesOfOneClient(t *testing.T) {
	const dir = "Bank/Bank - Muster/Anna - Steuerausweis"
	for name, c := range map[string]struct {
		years [][]string // the names the user gave, by year
		want  string
	}{
		"to and fro":    {[][]string{{"Konto"}, {"Depot"}, {"Konto"}}, ""},
		"its number":    {[][]string{{"Nr 4711"}}, ""}, // C219
		"as usual":      {[][]string{{"Konto", "Anhang"}, {"Anhang", "Konto"}}, ""},
		"with appendix": {[][]string{{"Konto"}, {"Konto", "Anhang"}, {"Konto", "Anhang"}}, "Konto"},
	} {
		t.Run(name, func(t *testing.T) {
			e, d := bankEnv(t)
			for i, words := range c.years {
				date := fmt.Sprintf("%d-12-31", 2021+i)
				for _, word := range words {
					before := e.files("archive")
					if r := d.next(t, e, word+date+".pdf", certificate("0012345 "+word, fmt.Sprintf("31.12.%d", 2021+i))); r.Counts.Review == 1 {
						d.fileLast(t, &ResolveValues{Category: "bankausweis", Issuer: "Musterbank", Date: date, Dir: dir, LearnScheme: true})
					}
					for _, f := range e.files("archive") {
						if to := dir + "/" + date + " " + word + ".pdf"; !slices.Contains(before, f) && f != to {
							d.moveInArchive(t, e, f, to)
						}
					}
				}
			}
			before := e.files("archive")
			if r := d.next(t, e, "next.pdf", certificate("0012345", "30.06.2026")); r.Counts.Filed != 1 {
				t.Fatalf("not filed: %+v", r.Counts)
			}
			for _, f := range e.files("archive") {
				if !slices.Contains(before, f) && (!strings.HasPrefix(f, dir) || !strings.Contains(f, c.want) || c.want == "" && (strings.Contains(f, "Konto") || strings.Contains(f, "Depot") || strings.Contains(f, "4711") || strings.Contains(f, "Anhang"))) {
					t.Errorf("filed as %s", f)
				}
			}
		})
	}
}

// A certificate that shows two clients, of which the policy has one, counts for that one. Once the user has
// added the other, it counts for neither of them, without index-archive --rekey: it taught the folder of the
// other client for the one known before (C253).
func TestClientAddedLater(t *testing.T) {
	const taxBruno = "Bank/Bank - Muster/Bruno - - Steuerausweis"
	e, d := bankEnv(t)
	d.stop()
	e.setPolicy(`clients: {"0012345": Anna, "0067890": Bruno}`, `clients: {"0012345": Anna}`)
	d = e.startProcessing(t)
	teach := func(date, dir string) {
		t.Helper()
		d.fileLast(t, &ResolveValues{Category: "bankausweis", Issuer: "Musterbank", Date: date, Dir: dir, LearnScheme: true})
	}
	d.next(t, e, "a1.pdf", certificate("0012345", "31.08.2026"))
	teach("2026-08-31", taxAnna)
	of := func(date string) []byte {
		return docgen.TextPDF("Musterbank\nSteuerauszug\nKundennummer 0067890\nDatum: " + date + "\nBevollmächtigt: 0012345")
	}
	if r := d.next(t, e, "b1.pdf", of("30.09.2026")); r.Counts.Filed != 1 {
		t.Fatalf("Bruno is not known yet: %+v", r.Counts)
	}
	id := d.queryStr(t, `SELECT file_id FROM files WHERE original_name = 'b1.pdf'`)
	if _, err := d.undo(t, id); err != nil {
		t.Fatal(err)
	}
	teach("2026-09-30", taxBruno)

	e.setPolicy(`clients: {"0012345": Anna}`, `clients: {"0012345": Anna, "0067890": Bruno}`)
	e.writePolicy(e.src)
	if _, err := d.cmd(t, "reload"); err != nil {
		t.Fatal(err)
	}
	if r := d.next(t, e, "a2.pdf", certificate("0012345", "31.10.2026")); r.Counts.Filed != 1 {
		t.Errorf("Anna is known: %+v", r.Counts)
	}
	if a, b := e.files("archive/"+taxAnna), e.files("archive/"+taxBruno); len(a) != 2 || len(b) != 1 {
		t.Errorf("Anna %v, Bruno %v", a, b)
	}
	renewed := "SELECT COUNT(*) FROM events WHERE event = 'extraction_done' AND data->>'$.rekey' = 1"
	if n := d.queryInt(t, renewed); n != 1 {
		t.Errorf("keys written again for %d documents, want the one that has changed", n)
	}
}
