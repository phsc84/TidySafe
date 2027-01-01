package api

import (
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/wire"
)

// wordsAt sets the words of a page below each other, each line 500 high, each character 100 wide.
func wordsAt(lines ...string) (page []extract.Word) {
	for l, line := range lines {
		at := 800
		for _, w := range strings.Fields(line) {
			n := 100 * len([]rune(w))
			page = append(page, extract.Word{Text: w, Left: at, Top: 1000 + 500*l, Right: at + n, Bottom: 1180 + 500*l})
			at += n + 100
		}
	}
	return page
}

// placesUI has a statement with its words: the account at the top, the date twice, the sender in capital letters.
func placesUI(t *testing.T) *testUI {
	u := newReviewUI(t)
	u.exec(`UPDATE review_items SET proposal_json = ? WHERE id = 'rv-000001'`,
		`{"method":"rule","rule_id":"r-0001","category":"konto","issuer":"Musterbank","issuer_text":"musterbank ag","date":"2026-11-03","date_source":"generic"}`)
	u.backend.words = map[string][][]extract.Word{fileA: {
		wordsAt("MUSTERBANK AG", "Kontoauszug Datum 03.11.2026", "Konto LI78 9999 9000 0001 2345 6", "Zahlung am 03.11.2026", "an CH12 9999 9000 0006 5432 1"),
		wordsAt("Musterbank AG Seite 2", "Konto LI78 9999 9000 0001 2345 6")}}
	return u
}

func TestPlaces(t *testing.T) {
	u := placesUI(t)
	ask := func() wire.Places { t.Helper(); return get[wire.Places](u, "/v1/waiting/rv-000001/places") }
	expect := func(what string, f wire.Found, text string, lines ...int) {
		t.Helper()
		var at []int // page*100 + line
		for _, s := range f.At {
			at = append(at, s.Page*100+(s.Top-1000)/500)
		}
		if f.Text != text || !reflect.DeepEqual(at, lines) {
			t.Errorf("%s: %q at %v, want %q at %v", what, f.Text, at, text, lines)
		}
	}
	p := ask()
	expect("account", p.Account, "Pages 1 and 2", 102, 201)
	expect("date, where it was taken from", p.Date, "Page 1", 101)
	expect("sender, first place", p.Sender, "Page 1", 100)
	if s := p.Account.At[0]; s != (wire.Spot{Page: 1, Left: 1400, Top: 2000, Right: 4000, Bottom: 2180}) {
		t.Errorf("the IBAN at %+v", s)
	}

	proposal := func(json string) { u.exec(`UPDATE review_items SET proposal_json = ? WHERE id = 'rv-000001'`, json) }
	proposal(`{"method":"rule","issuer":"Musterbank","issuer_text":"bank muster","date":"2026-11-03","date_source":"rule"}`)
	p = ask()
	expect("date of a rule", p.Date, "Page 1", 101, 103)
	expect("its name, if the other words are not printed", p.Sender, "Page 1", 100)
	proposal(`{"method":"llm","issuer":"Anna","date":"2026-11-05"}`)
	p = ask()
	expect("date that is not printed", p.Date, "Not on the pages shown")
	expect("sender that is not printed", p.Sender, "Not on the pages shown")
	proposal(`{"method":"archive","date":"2026-11"}`)
	p = ask()
	expect("only a month", p.Date, "Only the month is known")
	expect("no sender", p.Sender, "Nothing proposed")
	for _, pr := range []any{nil, `{"method":"llm","date":"soon"}`} {
		u.exec(`UPDATE review_items SET proposal_json = ? WHERE id = 'rv-000001'`, pr)
		if p = ask(); p.Date.Text != "Nothing proposed" || p.Date.At != nil {
			t.Errorf("without a date: %+v", p.Date)
		}
	}

	// Which IBAN is the account: the same answer as for folder and name (§10.8).
	accounts := u.backend.view.Policy.Accounts
	for _, c := range []struct {
		name, text, line, found string
		tone                    wire.Tone
		lines                   []int
		more                    bool // the other account is an own one, too
	}{
		{"own first", "LI78 9999 9000 0001 2345 6, CH12 9999 9000 0006 5432 1", "Privat, LI78 •••• 3456", "Pages 1 and 2", "", []int{102, 201}, false},
		{"another one before", "CH12 9999 9000 0006 5432 1, LI78 9999 9000 0001 2345 6", "Not clear, another IBAN stands before yours: Privat, LI78 •••• 3456",
			"Not clear. Pages 1 and 2", wire.ToneWarning, []int{102, 104, 201}, false},
		{"two own ones", "LI78 9999 9000 0001 2345 6, CH12 9999 9000 0006 5432 1",
			"Not clear, several of your accounts: Privat, LI78 •••• 3456; CH12 •••• 4321", "Not clear. Pages 1 and 2", wire.ToneWarning, []int{102, 104, 201}, true},
		{"foreign", "CH12 9999 9000 0006 5432 1", "No IBAN of your accounts", "No own account", "", nil, false},
		{"none", "Rechnung", "No IBAN in the document", "No own account", "", nil, false},
	} {
		delete(accounts, "CH1299999000000654321")
		if c.more {
			accounts["CH1299999000000654321"] = ""
		}
		u.backend.texts[fileA] = c.text
		if a := u.item("rv-000001").Account; a == nil || a.Text != c.line || a.Tone != c.tone {
			t.Errorf("%s: %+v", c.name, a)
		}
		expect(c.name, ask().Account, c.found, c.lines...)
	}
	u.backend.texts[fileA] = "LI78 9999 9000 0001 2345 6"
	if a := get[wire.Waiting](u, "/v1/waiting/rv-000001?reveal=1").Account; a.Text != "Privat, LI7899999000000123456" {
		t.Errorf("revealed: %+v", a)
	}
	u.backend.view.Policy.Accounts = nil
	if a := u.item("rv-000001").Account; a != nil {
		t.Errorf("without accounts in the settings: %+v", a)
	}

	u.backend.words[fileA] = [][]extract.Word{nil, nil}
	proposal(`{"method":"llm","issuer":"Anna","date":"2026-11-05"}`)
	expect("nothing could be read", ask().Date, "No text on the pages shown")

	// Places only: not a word of the document.
	u = placesUI(t)
	w := u.v1("GET", "/v1/waiting/rv-000001/places", nil)
	for _, word := range []string{"MUSTERBANK", "Musterbank", "9999", "2026-11", "Kontoauszug"} {
		if strings.Contains(w.Body.String(), word) {
			t.Errorf("%s is in the answer: %s", word, w.Body)
		}
	}
	if w := u.v1("GET", "/v1/waiting/rv-999999/places", nil); w.Code != http.StatusNotFound {
		t.Errorf("no such item: %d", w.Code)
	}
	for err, code := range map[error]int{pipeline.ErrNoDocument: http.StatusNotFound, errors.New("disk"): http.StatusInternalServerError} {
		u.backend.err = err
		if w := u.v1("GET", "/v1/waiting/rv-000001/places", nil); w.Code != code {
			t.Errorf("%v: %d", err, w.Code)
		}
	}
}
