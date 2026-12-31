package pcgui

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/pcapp"
	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/wire"
)

const rv1, rv2 = "/v1/waiting/rv-000001", "/v1/waiting/rv-000002"

// waitingShown opens rv-000001 with an example.
func waitingShown(t *testing.T, name string) (*session, *fakeMac, *fakeApp, *fakeFront, *waitingPage) {
	t.Helper()
	s, m, a, f := started(t)
	m.set(func() {
		m.answer[rv1], m.answer[rv2] = name, "waiting_payment"
		m.answer[rv1+"/preview"], m.answer[rv2+"/preview"] = previewOK, "preview"
	})
	s.goTo(wire.Target{Page: wire.PageWaiting, ID: "rv-000001"})
	f.until(t, "the document", s.page.loaded)
	return s, m, a, f, s.page.(*waitingPage)
}

const previewOK = `{"api":1,"shell":{"mode":"supervised"},"page":{"place":{"folder":"Rechnungen/2026","file":"x.pdf","full":"/Volumes/Archiv/Rechnungen/2026/x.pdf"},"date":"2026-12-03"}}`

func button(t *testing.T, s *session, id string) view.Button {
	t.Helper()
	for _, b := range view.ButtonsOf(s.screen().page.Blocks) {
		if b.ID == id {
			return b
		}
	}
	return view.Button{Disabled: true}
}

func (m *fakeMac) count(call string) (n int) {
	for _, c := range m.called() {
		if c == call {
			n++
		}
	}
	return n
}

func TestFileNow(t *testing.T) {
	s, m, _, f, p := waitingShown(t, "waiting")
	b := button(t, s, "file")
	if b.Disabled || s.screen().page.CtrlEnter != "file" {
		t.Fatalf("%+v", b)
	}
	m.set(func() {
		m.posted = `{"api":1,"shell":{},"page":{"message":"scan.pdf was filed as X.","tone":"ok","next":{"page":"waiting","id":"rv-000002"}}}`
	})
	s.act(b.Act)
	if b := button(t, s, "file"); b.Text != "Filing…" || !b.Disabled {
		t.Errorf("%+v", b)
	}
	s.act(b.Act) // nothing is sent twice
	f.until(t, "the next document", func() bool { return s.at.ID == "rv-000002" && s.page.loaded() })
	if n := m.count("POST " + rv1 + "/file"); n != 1 {
		t.Errorf("sent %d times", n)
	}
	for i, c := range m.called() {
		if strings.HasSuffix(c, "/file") && (!strings.Contains(m.sent()[i], `"version":3`) ||
			!strings.Contains(m.sent()[i], `"expect":"`+p.st.Preview.Place.Full+`"`) || !strings.Contains(m.sent()[i], `"category":"rechnung"`)) {
			t.Error(m.sent()[i])
		}
	}
	if s.message == nil || s.message.Text != "scan.pdf was filed as X." {
		t.Errorf("%+v", s.message)
	}
	if s.goBack(); s.at.Page != wire.PageDashboard {
		t.Errorf("back leads to %+v", s.at)
	}
}

// File now waits for the result of what is on the screen; a newer input makes an older result worthless.
func TestLiveResult(t *testing.T) {
	s, m, _, f, p := waitingShown(t, "waiting")
	s.input("sender", "Muster", false)
	if !button(t, s, "file").Disabled || !p.st.Changed || button(t, s, "reset").Text == "" {
		t.Fatal("the old result still counts")
	}
	s.input("sender", "Musterhaus", false)
	f.until(t, "the result", func() bool { return p.st.Fresh })
	if n := m.count("POST " + rv1 + "/preview"); n != 1 {
		t.Errorf("%d requests for one pause", n)
	}
	if b := m.sent()[len(m.sent())-1]; !strings.Contains(b, `"sender":"Musterhaus"`) {
		t.Error(b)
	}
	if button(t, s, "file").Disabled || p.st.Preview.Place.File != "x.pdf" {
		t.Error("the new result does not count")
	}

	hold := make(chan struct{})
	m.set(func() { m.hold = hold })
	s.input("sender", "A", false)
	f.until(t, "a request", func() bool { return m.count("POST "+rv1+"/preview") == 2 })
	s.input("sender", "B", false) // cancels it
	m.set(func() { m.hold = nil; m.answer[rv1+"/preview"] = strings.Replace(previewOK, "x.pdf", "b.pdf", 2) })
	close(hold)
	f.until(t, "the last result", func() bool { return p.st.Fresh })
	if p.st.Preview.Place.File != "b.pdf" {
		t.Errorf("%+v", p.st.Preview)
	}
	s.act(view.Act{Name: view.ActReset})
	f.until(t, "the proposal", func() bool { return p.st.Fresh })
	if p.st.Changed || p.st.Values != p.base {
		t.Errorf("%+v", p.st.Values)
	}
}

func TestDateField(t *testing.T) {
	s, _, _, f, p := waitingShown(t, "waiting")
	s.input("date", "3.12.2026", false)
	f.until(t, "the result", func() bool { return p.st.Fresh })
	if p.st.Values.Date != "3.12.2026" {
		t.Error("the field changes while the user types")
	}
	s.input("date", "3.12.2026", true)
	if p.st.Values.Date != "2026-12-03" || !p.st.Fresh {
		t.Errorf("%+v", p.st.Values)
	}
}

// The usual payment of a sender is filled in once; what the user chooses stays.
func TestUsualPayment(t *testing.T) {
	s, m, _, f, p := waitingShown(t, "waiting_payment")
	m.set(func() {
		m.answer[rv1+"/preview"] = `{"api":1,"shell":{},"page":{"place":{"full":"x"},"paid":true,"payment":"Karte-Anna","open":["paid on"]}}`
	})
	s.input("payment", "", false)
	f.until(t, "the result", func() bool { return p.st.Fresh })
	if p.st.Values.Payment != "" {
		t.Error("the user's choice is gone")
	}
	s.act(view.Act{Name: view.ActReset})
	p.st.Values.Payment = ""
	s.input("sender", "Anna", false)
	f.until(t, "the payment", func() bool { return p.st.Fresh && p.st.Values.Payment == "Karte-Anna" })
}

func TestRefusedFields(t *testing.T) {
	s, m, _, f, p := waitingShown(t, "waiting")
	m.set(func() {
		m.fail["POST "+rv1+"/file"] = &pcapp.Refused{Status: 422, Code: wire.CodeFields, Message: "Nothing was moved.", Fields: map[string]string{"suffix": "too long", "file": "bad"}}
	})
	s.act(view.Act{Name: view.ActFile})
	f.until(t, "the refusal", func() bool { return s.running == "" })
	if !p.st.More || f.focused != "file" || s.message == nil || !button(t, s, "file").Disabled {
		t.Errorf("%+v %q %+v", p.st, f.focused, s.message)
	}
	s.input("file", "good", false)
	s.input("suffix", "s", false)
	f.until(t, "the result", func() bool { return p.st.Fresh })
	if button(t, s, "file").Disabled {
		t.Error("corrected fields still block")
	}
}

// 409: the item is loaded again, the input stays and gets a new result.
func TestConflict(t *testing.T) {
	s, m, _, f, p := waitingShown(t, "waiting")
	s.input("sender", "Mine", false)
	f.until(t, "the result", func() bool { return p.st.Fresh })
	m.set(func() {
		m.fail["POST "+rv1+"/file"] = refusedWith(wire.CodeConflict, "The target has changed. Check it again.")
	})
	n, k := m.count("GET "+rv1), m.count("POST "+rv1+"/preview")
	s.act(view.Act{Name: view.ActFile})
	f.until(t, "the item again", func() bool { return m.count("GET "+rv1) == n+1 && m.count("POST "+rv1+"/preview") == k+1 && p.st.Fresh })
	if p.st.Values.Sender != "Mine" || s.message == nil || !strings.Contains(s.message.Text, "target has changed") {
		t.Errorf("%+v %+v", p.st.Values, s.message)
	}
}

// The answer to File now is lost: it is not sent again, the item tells what happened.
func TestFileLost(t *testing.T) {
	s, m, _, f, _ := waitingShown(t, "waiting")
	m.set(func() { m.fail["POST "+rv1+"/file"] = pcapp.ErrLost })
	s.act(view.Act{Name: view.ActFile})
	f.until(t, "the question", func() bool { return s.message != nil })
	m.set(func() { m.answer[rv1] = strings.Replace(exampleText(t, "waiting"), `"version": 3`, `"version": 4`, 1) })
	f.until(t, "the next document", func() bool { return s.at.ID == "rv-000002" })
	if m.count("POST "+rv1+"/file") != 1 || !strings.Contains(s.message.Text, "was filed as") {
		t.Errorf("%+v", s.message)
	}
}

func exampleText(t *testing.T, name string) string {
	t.Helper()
	b, err := example(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestInputStays(t *testing.T) {
	s, _, _, f, p := waitingShown(t, "waiting")
	s.input("suffix", "bezahlt", false)
	s.goTo(wire.Target{Page: wire.PageDashboard})
	f.until(t, "the Dashboard", s.page.loaded)
	s.goBack()
	f.until(t, "the document", func() bool { return s.page == sheet(p) && p.st.Fresh })
	if p.st.Values.Suffix != "bezahlt" || !p.st.More {
		t.Errorf("%+v", p.st)
	}
}

func TestDryRun(t *testing.T) {
	s, m, _, f, p := waitingShown(t, "waiting_dry_run")
	b := button(t, s, "file")
	if !b.Disabled || !strings.Contains(b.Tip, "Dry run") {
		t.Errorf("%+v", b)
	}
	s.input("sender", "Test", false)
	f.until(t, "the result", func() bool { return p.st.Fresh })
	s.act(view.Act{Name: view.ActFile})
	if m.count("POST "+rv1+"/file") != 0 {
		t.Error("sent in dry run")
	}
}

// The unmasked answer is given up when the page is left.
func TestReveal(t *testing.T) {
	s, m, _, f, p := waitingShown(t, "waiting")
	s.act(view.Act{Name: view.ActReveal})
	f.until(t, "the page", func() bool {
		return m.count("GET "+rv1+"?reveal=1") == 1 && s.times[keyOf(s.at)] == testNow && s.loadGen > 0 && p.w != nil
	})
	s.goTo(wire.Target{Page: wire.PageDashboard})
	if p.w != nil {
		t.Error("the unmasked answer is kept")
	}
	s.goBack()
	f.until(t, "the masked page", s.page.loaded)
	if m.count("GET "+rv1) != 2 || m.count("GET "+rv1+"?reveal=1") != 1 {
		t.Error(m.called())
	}
}

func TestDocumentPage(t *testing.T) {
	s, m, _, f := started(t)
	id := strings.Repeat("e", 64)
	path := "/v1/documents/" + id
	m.set(func() { m.answer[path], m.answer[rv1] = "document_confirm", "waiting" })
	s.goTo(wire.Target{Page: wire.PageDocument, ID: id})
	f.until(t, "the document", s.page.loaded)
	p := s.page.(*documentPage)
	if !button(t, s, "confirm").Disabled {
		t.Error("Confirm without a sender")
	}
	s.input("sender", "Strom AG", false)
	m.set(func() {
		m.fail["POST "+path+"/confirm"] = &pcapp.Refused{Status: 422, Code: wire.CodeFields, Message: "No.", Fields: map[string]string{"sender": "wrong"}}
	})
	s.act(button(t, s, "confirm").Act)
	f.until(t, "the refusal", func() bool { return s.running == "" })
	if f.focused != "sender" || p.errs["sender"] == "" {
		t.Errorf("%q %v", f.focused, p.errs)
	}
	m.set(func() {
		delete(m.fail, "POST "+path+"/confirm")
		m.posted = `{"api":1,"shell":{},"page":{"message":"Done.","next":{"page":"waiting","id":"rv-000001"}}}`
	})
	s.act(button(t, s, "confirm").Act)
	n := m.count("GET " + path)
	f.until(t, "the page again", func() bool { return m.count("GET "+path) > n && !p.typed })
	s.act(view.Act{Name: view.ActCorrect})
	f.until(t, "the review", func() bool { return s.at.ID == "rv-000001" && s.page.loaded() })
}

func TestShrink(t *testing.T) {
	if img := shrink(image.NewGray(image.Rect(0, 0, 6000, 9000))); img.Bounds().Dy() > maxPicture || img.Bounds().Dx() != 1500 {
		t.Error(img.Bounds())
	}
	small := image.NewGray(image.Rect(0, 0, 100, 100))
	if shrink(small) != image.Image(small) {
		t.Error("a small image was changed")
	}
}

// An image that comes after the page was left is dropped.
func TestPicture(t *testing.T) {
	s, m, _, f, _ := waitingShown(t, "waiting")
	got := 0
	s.picture("/v1/documents/x/pages/1", func(img image.Image) {
		if img != nil {
			got++
		}
	})
	f.until(t, "the image", func() bool { return got == 1 })
	s.pictures <- struct{}{} // both places are taken
	s.pictures <- struct{}{}
	s.picture("/v1/documents/x/pages/2", func(image.Image) { got++ })
	s.goTo(wire.Target{Page: wire.PageDashboard})
	<-s.pictures
	f.until(t, "the Dashboard", s.page.loaded)
	if got != 1 || m.count("IMG /v1/documents/x/pages/2") != 0 {
		t.Error("an image of a page that was left")
	}
}

// The result shows the path without the file name, then the name (C141).
func TestResultRows(t *testing.T) {
	const windows = `{"api":1,"shell":{"mode":"supervised"},"page":{"place":{"folder":"Bank\\2026","file":"x.pdf","full":"M:\\Archiv\\Bank\\2026\\x.pdf"},"date":"2026-12-03"}}`
	for _, c := range []struct{ answer, path string }{{previewOK, "/Volumes/Archiv/Rechnungen/2026"}, {windows, `M:\Archiv\Bank\2026`}} {
		s, m, _, f, p := waitingShown(t, "waiting")
		m.set(func() { m.answer[rv1+"/preview"] = c.answer })
		s.input("sender", "Musterhaus", false)
		f.until(t, "the result", func() bool { return p.st.Fresh })
		var rows []view.Fact
		var walk func([]view.Block)
		walk = func(list []view.Block) {
			for _, b := range list {
				switch b := b.(type) {
				case view.Split:
					walk(b.Left)
					walk(b.Right)
				case view.Card:
					walk(b.Blocks)
				case view.Facts:
					if b.ID == "result" {
						rows = b.Rows
					}
				}
			}
		}
		walk(s.screen().page.Blocks)
		if len(rows) != 3 || rows[0].Name != "Full path" || rows[0].Text != c.path || rows[1].Name != "File name" || rows[1].Text != "x.pdf" || rows[2].Name != "Please add" {
			t.Errorf("%+v", rows)
		}
	}
}

// trashable is the waiting example with the content the fake Mac sends.
func trashable(t *testing.T) (s *session, m *fakeMac, f *fakeFront) {
	t.Helper()
	s, m, _, f, _ = waitingShown(t, "waiting")
	const content = "ed7002b439e9ac845f22357d822bac1444730fbdb6016d3ec9432297b9ec9f73"
	m.set(func() {
		m.answer[rv1] = strings.ReplaceAll(exampleText(t, "waiting"), strings.Repeat("a", 64), content)
	})
	s.reload()
	f.until(t, "the document", func() bool { return s.page.(*waitingPage).w.FileID == content })
	f.down = t.TempDir()
	m.set(func() {
		m.posted = `{"api":1,"shell":{},"page":{"message":"Done on the Mac.","tone":"ok","next":{"page":"waiting","id":"rv-000002"}}}`
	})
	return s, m, f
}

func TestDelete(t *testing.T) {
	s, m, f := trashable(t)
	b := button(t, s, "delete")
	f.yes = false
	s.act(b.Act)
	if s.running != "" || len(f.asked) != 1 || m.count("POST "+rv1+"/delete") != 0 {
		t.Fatalf("canceled: %q %v", s.running, f.asked)
	}
	f.yes = true
	s.act(b.Act)
	f.until(t, "the next document", func() bool { return s.at.ID == "rv-000002" && s.page.loaded() })
	if m.count("POST "+rv1+"/delete") != 1 || s.message == nil || s.message.Text != "Done on the Mac." {
		t.Errorf("%v %+v", m.called(), s.message)
	}
	if files, _ := os.ReadDir(f.down); len(files) != 0 {
		t.Error("Delete saves nothing")
	}
}

// The Mac gives up its copy only after the whole document is in Downloads (C143).
func TestMoveBack(t *testing.T) {
	s, m, f := trashable(t)
	s.act(button(t, s, "return").Act)
	if b := button(t, s, "return"); !b.Disabled || !button(t, s, "delete").Disabled || !button(t, s, "file").Disabled {
		t.Errorf("while it runs: %+v", b)
	}
	f.until(t, "the next document", func() bool { return s.at.ID == "rv-000002" && s.page.loaded() })
	files, _ := os.ReadDir(f.down)
	if len(files) != 1 || !strings.Contains(s.message.Text, files[0].Name()) {
		t.Fatalf("%v %+v", files, s.message)
	}
	if fi, err := files[0].Info(); err != nil || fi.ModTime().Year() != 2024 { // the time of the document (C235)
		t.Errorf("saved with another time: %v %v", fi, err)
	}
	saved, given := -1, -1
	for i, c := range m.called() {
		if strings.HasPrefix(c, "FILE ") {
			saved = i
		} else if c == "POST "+rv1+"/return" {
			given = i
		}
	}
	if saved < 0 || given < saved {
		t.Error(m.called())
	}
}

func TestMoveBackFails(t *testing.T) {
	// Another content than the Mac named: nothing is saved, and the Mac keeps the document.
	s, m, _, f, p := waitingShown(t, "waiting")
	f.down = t.TempDir()
	s.act(view.Act{Name: view.ActReturn})
	f.until(t, "the failure", func() bool { return s.running == "" })
	files, _ := os.ReadDir(f.down)
	if len(files) != 0 || m.count("POST "+rv1+"/return") != 0 || !strings.HasPrefix(s.message.Text, "Nothing was changed.") || s.page != sheet(p) {
		t.Errorf("%v %+v", files, s.message)
	}
	// The Mac refuses: the copy stays, and the message says so.
	s, m, f = trashable(t)
	m.set(func() {
		m.fail["POST "+rv1+"/return"] = &pcapp.Refused{Status: 409, Code: wire.CodeConflict, Message: "This item changed."}
	})
	s.act(view.Act{Name: view.ActReturn})
	f.until(t, "the refusal", func() bool { return s.running == "" })
	files, _ = os.ReadDir(f.down)
	if len(files) != 1 || !strings.Contains(s.message.Text, "A copy is on this PC: "+f.down) {
		t.Errorf("%v %+v", files, s.message)
	}
}

// The folder chosen in Settings counts instead of Downloads (C231).
func TestMoveBackToChosenFolder(t *testing.T) {
	s, m, f := trashable(t)
	app := s.opt.App.(*fakeApp)
	app.settings.MoveBackFolder = filepath.Join(t.TempDir(), "gone")
	s.act(view.Act{Name: view.ActReturn})
	f.until(t, "the missing folder", func() bool { return s.running == "" })
	if m.count("POST "+rv1+"/return") != 0 || !strings.Contains(s.message.Text, app.settings.MoveBackFolder+" was not found") {
		t.Fatalf("%v %+v", m.called(), s.message)
	}
	app.settings.MoveBackFolder = t.TempDir()
	if b := button(t, s, "return"); !strings.Contains(b.Tip, app.settings.MoveBackFolder) {
		t.Error(b.Tip)
	}
	s.act(view.Act{Name: view.ActReturn})
	f.until(t, "the next document", func() bool { return s.at.ID == "rv-000002" && s.page.loaded() })
	chosen, _ := os.ReadDir(app.settings.MoveBackFolder)
	down, _ := os.ReadDir(f.down)
	if len(chosen) != 1 || len(down) != 0 || !strings.Contains(s.message.Text, app.settings.MoveBackFolder) {
		t.Errorf("%v %v %+v", chosen, down, s.message)
	}
}

func TestRestore(t *testing.T) {
	s, m, _, f := started(t)
	id := strings.Repeat("a", 64)
	path := "/v1/documents/" + id
	m.set(func() {
		m.answer[path], m.answer[rv1] = "document_trash", "waiting"
		m.posted = `{"api":1,"shell":{},"page":{"message":"Back.","next":{"page":"waiting","id":"rv-000001"}}}`
	})
	s.goTo(wire.Target{Page: wire.PageDocument, ID: id})
	f.until(t, "the document", s.page.loaded)
	s.act(button(t, s, "restore").Act)
	f.until(t, "the review", func() bool { return s.at.ID == "rv-000001" && s.page.loaded() })
	if m.count("POST "+path+"/restore") != 1 {
		t.Error(m.called())
	}
}

func TestBin(t *testing.T) {
	s, m, _, f := started(t)
	s.goTo(wire.Target{Page: wire.PageBin})
	f.until(t, "the bin", s.page.loaded)
	if !button(t, s, "restore").Disabled {
		t.Error("nothing is selected")
	}
	s.input(inputSelect+"bin", "50", true) // has arrived again
	if !button(t, s, "restore").Disabled {
		t.Error("cannot be restored")
	}
	s.input(inputSelect+"bin", "60", true)
	m.set(func() {
		m.posted = `{"api":1,"shell":{},"page":{"message":"Back.","next":{"page":"waiting","id":"rv-000001"}}}`
	})
	path := "POST /v1/documents/" + strings.Repeat("a", 64) + "/restore"
	s.act(button(t, s, "restore").Act)
	f.until(t, "the bin again", func() bool { return m.count(path) == 1 && m.count("GET /v1/bin") == 2 && s.running == "" })
	if s.at.Page != wire.PageBin || s.message == nil || s.message.Text != "Back." {
		t.Errorf("%+v %+v", s.at, s.message)
	}
	f.yes = false
	s.act(button(t, s, "empty").Act)
	if m.count("POST /v1/bin/empty") != 0 || len(f.asked) != 1 || !strings.Contains(f.asked[0], "All 2 documents") || !strings.Contains(f.asked[0], "Mac's Trash") {
		t.Errorf("asked: %v", f.asked)
	}
	f.yes = true
	s.act(button(t, s, "empty").Act)
	f.until(t, "emptied", func() bool { return m.count("GET /v1/bin") == 3 && s.running == "" })
	if n := len(m.sent()); !strings.Contains(strings.Join(m.sent()[:n], "\n"), `{"up_to":60}`) {
		t.Error(m.sent())
	}
}

// The values of a similar document are taken over one by one or all at once; the date stays open (C215).
func TestTakeOver(t *testing.T) {
	s, m, _, f, p := waitingShown(t, "waiting_similar")
	m.set(func() {
		m.answer[rv1+"/preview"] = `{"api":1,"shell":{},"page":{"place":{"full":"‹x›"},"paid":true,"open":["paid on"]}}`
	})
	s.act(button(t, s, "take_payment").Act)
	if v := p.st.Values; v.Payment != "Karte-Anna" || v.Sender != "" || v.Suffix != "" {
		t.Errorf("one field: %+v", v)
	}
	if b := button(t, s, "take_payment"); b.Text != "Taken over" || !b.Disabled {
		t.Errorf("%+v", b)
	}
	f.until(t, "the result", func() bool { return p.st.Fresh })
	s.input("sender", "Anders", false)
	if button(t, s, "take_sender").Disabled {
		t.Error("another value cannot be replaced")
	}
	s.act(button(t, s, "take").Act)
	f.until(t, "the result", func() bool { return p.st.Fresh })
	if v := p.st.Values; v.Payment != "Karte-Anna" || v.Sender != "Musteramt" || v.Suffix != "Vignette" || v.Date != "" || !p.st.More {
		t.Errorf("all fields: %+v", v)
	}
	if !button(t, s, "take").Disabled {
		t.Error("there is nothing left to take over")
	}
	s.act(view.Act{Name: view.ActReset})
	if v := p.st.Values; v.Payment != "" || v.Sender != "" || v.Suffix != "" {
		t.Errorf("after Reset: %+v", v)
	}
}

// The page of a waiting document leads back to where it is filed (C214).
func TestBackToFiling(t *testing.T) {
	s, m, _, f := started(t)
	id := strings.Repeat("a", 64)
	m.set(func() { m.answer["/v1/documents/"+id], m.answer[rv1] = "document", "waiting" })
	s.goTo(wire.Target{Page: wire.PageDocument, ID: id})
	f.until(t, "the document", s.page.loaded)
	want := wire.Target{Page: wire.PageWaiting, ID: "rv-000001"}
	c := s.screen().page.Crumbs
	if len(c) != 2 || c[1].To.Page != want.Page || c[1].To.ID != want.ID || c[1].Text != button(t, s, "decide").Text {
		t.Errorf("%+v", c)
	}
}
