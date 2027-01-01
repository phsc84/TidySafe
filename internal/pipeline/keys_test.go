package pipeline

import (
	"fmt"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/extract"
)

// The keys of all documents are looked at again after a start and after accounts or clients have changed; what the
// user asks for comes first, and the next scan goes on where this one ended (§10.8, C253).
func TestCheckKeysMakesWay(t *testing.T) {
	d := newEnv(t).start()
	const own = "LI7899999000000123456"
	doc := archived{method: "user", category: "kontoauszug", issuer: "Musterbank", date: "2026-11-01", account: "old", text: "Musterbank\nIBAN " + own}
	docs := make([]archived, 3)
	for i := range docs {
		docs[i] = doc
		docs[i].rel = fmt.Sprintf("Bank/%d.pdf", i)
	}
	docs[2].text = "" // nothing is known about it
	ids := d.knows(t, docs...)
	d.do(func() {
		stale := func() int { return one[int](d.Daemon, `SELECT COUNT(*) FROM sender_keys WHERE hash = 'old'`) }
		d.run.keys = keyCheck{due: true}
		for len(d.again) > 0 {
			<-d.again
		}
		d.queue <- job{fn: func() (any, error) { return nil, nil }, reply: make(chan jobResult, 1)}
		if d.checkKeys() || stale() != 2 || len(d.again) != 1 {
			t.Errorf("with a command waiting: %d documents left, %d scans due", stale(), len(d.again))
		}
		<-d.queue
		if !d.checkKeys() || stale() != 1 {
			t.Errorf("afterwards: %d documents with an old key, want the one without a text", stale())
		}
		if got := one[string](d.Daemon, `SELECT file_id FROM sender_keys WHERE hash = 'old'`); got != ids[2] {
			t.Errorf("old key of %s", got)
		}
		if _, err := d.ix.DB().Exec(`UPDATE sender_keys SET hash = 'old'`); err != nil {
			t.Error(err)
		}
		if !d.checkKeys() || stale() != 3 {
			t.Error("looked at again although nothing has changed")
		}
	})
}

// A sender known only from documents of a category that the policy does not have any more is known all the same:
// its letter that mentions another sender is not one of that one (§10.8, C252).
func TestSenderOnlyInRemovedCategory(t *testing.T) {
	d := newEnv(t).start()
	ids := d.knows(t,
		archived{rel: "Alt/a.pdf", method: "user", category: "alt", issuer: "Hausverwaltung Beispiel", date: "2026-10-01", text: "Hausverwaltung Beispiel\nAbrechnung"},
		archived{rel: "Rechnungen/2026/b.pdf", method: "user", category: "rechnung", issuer: "Telemuster", date: "2026-11-01", text: "Telemuster AG\nRechnung"})
	d.do(func() {
		if _, err := d.ix.DB().Exec(`UPDATE files SET issuer_text = LOWER(issuer)`); err != nil {
			t.Error(err)
		}
		for text, want := range map[string]string{
			"Telemuster AG\nRechnung":                               "Telemuster",
			"Hausverwaltung Beispiel\nAnteil Telemuster AG":         "",
			"Hausverwaltung Beispiel\nAbrechnung für das Jahr 2026": "",
		} {
			pr, hint := d.archiveMatch(&study{fileID: fmt.Sprintf("%064x", 99), name: "neu.pdf", facts: d.factsOf(extract.TypePDF, text)})
			got := ""
			if pr != nil {
				got = pr.Issuer
			}
			if got != want {
				t.Errorf("%q is taken for one of %q, want %q", text, got, want)
			}
			if only := strings.Contains(text, "Abrechnung"); only != (hint != nil && hint.issuer == "Hausverwaltung Beispiel" && len(hint.categories) == 0) {
				t.Errorf("%q: what is known about the sender: %+v", text, hint)
			}
		}
		refs, err := d.queryRefs(`FROM files f WHERE f.file_id = ?`, ids[0])
		if err != nil || len(refs) != 1 {
			t.Errorf("references %v, %v", refs, err)
			return
		}
		if pr := d.severalSenders(&study{}, "iban", refs, []string{"A", "B"}); pr != nil {
			t.Errorf("proposed a category that the policy does not have: %+v", pr)
		}
	})
}
