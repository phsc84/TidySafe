package pcgui

import (
	"errors"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/wire"
)

// legendOf are the lines below the page images.
func legendOf(s *session) string {
	var lines []string
	view.Walkthrough(s.screen().page.Blocks, func(b view.Block) {
		if l, ok := b.(view.Legend); ok {
			for _, r := range l.Rows {
				lines = append(lines, r.Name+" "+r.Text)
			}
		}
	})
	return strings.Join(lines, ", ")
}

// The places are asked for after the page, once for each version of the document (C245).
func TestPlacesComeLater(t *testing.T) {
	const get = "GET " + rv1 + "/places"
	s, m, _, f, p := waitingShown(t, "waiting") // without an answer for the places
	if button(t, s, "file").Disabled {
		t.Error("the page waits for the places")
	}
	f.until(t, "the failure", func() bool { return p.st.PlacesFailed })
	if l := legendOf(s); l != "Sender Could not be looked for, Account Could not be looked for, Date Could not be looked for" || s.message != nil {
		t.Errorf("%q, message %+v", l, s.message)
	}

	// The next loading asks again. While the answer is open, nothing is asked twice.
	hold := make(chan struct{})
	m.set(func() { m.answer[rv1+"/places"] = "places" })
	s.reload()
	f.until(t, "the places", func() bool { return p.st.Places != nil })
	const all = "Sender Page 1, Account Pages 1 and 2, Date Page 1"
	if l := legendOf(s); l != all || p.st.PlacesFailed {
		t.Errorf("%q", l)
	}
	s.reload()
	f.until(t, "the page again", func() bool { return m.count("GET "+rv1) == 3 && s.page.loaded() })
	if n := m.count(get); n != 2 {
		t.Errorf("asked %d times for the same version", n)
	}

	// Another version has other places: the old ones go at once.
	m.set(func() { m.answer[rv1] = strings.Replace(exampleText(t, "waiting"), `"version": 3`, `"version": 4`, 1) })
	s.reload()
	f.until(t, "the new version", func() bool { return p.w.Version == 4 })
	f.until(t, "its places", func() bool { return p.st.Places != nil && m.count(get) == 3 })
	s.input("date", "2026-11-04", false)
	if l := legendOf(s); l != "Sender Page 1, Account Pages 1 and 2, Date Changed by you" {
		t.Errorf("%q", l)
	}
	s.input("date", "2026-11-03", false)
	if l := legendOf(s); l != all {
		t.Errorf("the old value again: %q", l)
	}

	// An answer for a page that was left does not count; the document asks again when it is shown.
	m.set(func() { m.answer[rv1] = strings.Replace(exampleText(t, "waiting"), `"version": 3`, `"version": 5`, 1) })
	s.reload()
	f.until(t, "version 5", func() bool { return p.w.Version == 5 && !p.finding })
	p.foundIn = 0
	m.set(func() { m.hold = hold })
	p.find(s)
	p.find(s)
	if l := legendOf(s); l != "Sender Looking for it…, Account Looking for it…, Date Looking for it…" {
		t.Errorf("%q", l)
	}
	f.until(t, "the request", func() bool { return m.count(get) == 5 })
	s.goTo(wire.Target{Page: wire.PageDashboard})
	m.set(func() { m.hold = nil })
	close(hold)
	f.until(t, "the end of the request", func() bool { return !p.finding })
	if p.st.Places != nil || p.st.PlacesFailed {
		t.Errorf("an answer for a page that was left: %+v %v", p.st.Places, p.st.PlacesFailed)
	}
	s.goTo(wire.Target{Page: wire.PageWaiting, ID: "rv-000001"})
	f.until(t, "the places", func() bool { return p.st.Places != nil })
}

func TestNoPlacesWithoutImagesOrForm(t *testing.T) {
	s, m, _, f := started(t)
	m.set(func() {
		m.answer[rv1], m.answer[rv2] = "waiting_unfiled", strings.Replace(exampleText(t, "waiting_payment"), `"pages": 5`, `"pages": 0`, 1)
		m.fail["GET "+rv1+"/places"] = errors.New("not asked for")
	})
	for _, id := range []string{"rv-000001", "rv-000002"} {
		s.goTo(wire.Target{Page: wire.PageWaiting, ID: id})
		f.until(t, "the document", s.page.loaded)
		if l := legendOf(s); l != "" || s.page.(*waitingPage).finding {
			t.Errorf("%s: %q", id, l)
		}
	}
	if n := m.count("GET "+rv1+"/places") + m.count("GET "+rv2+"/places"); n != 0 {
		t.Errorf("asked %d times", n)
	}
}
