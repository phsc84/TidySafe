package pcgui

import (
	"context"
	"errors"
	"image"
	"io"
	"strings"

	"github.com/phsc84/tidysafe/internal/pcapp"
	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/wire"
)

// setValue changes a field of v and reports whether it is another value.
func setValue(v *wire.Values, field, value string) bool {
	if b := map[string]*bool{"month_only": &v.MonthOnly, "learn": &v.Learn}[field]; b != nil {
		on := value != ""
		changed := *b != on
		*b = on
		return changed
	}
	f := map[string]*string{"category": &v.Category, "sender": &v.Sender, "date": &v.Date, "payment": &v.Payment, "folder": &v.Folder,
		"file": &v.File, "suffix": &v.Suffix}[field]
	if f == nil || *f == value {
		return false
	}
	*f = value
	return true
}

// waitingPage is §18.6.3. What the user has entered stays until the document is filed or the window is
// closed.
type waitingPage struct {
	id     string
	w      *wire.Waiting
	reveal bool
	base   wire.Values // the proposal as it was loaded
	st     view.WaitingState

	needs  bool // NeedsMore, as it was before
	paid   bool // the user has chosen "Paid with"
	tidy   bool // the date field was left: show the Mac's form
	gen    int  // of the live result
	cancel context.CancelFunc
}

func (p *waitingPage) loaded() bool { return p.w != nil }

func (p *waitingPage) path(more string) string { return "/v1/waiting/" + p.id + more }

func (p *waitingPage) load(s *session) {
	path := p.path("")
	if p.reveal {
		path += "?reveal=1"
	}
	fetch(s, path, func(w wire.Waiting) {
		kept := p.st.Changed
		p.w = &w
		p.base = w.Values
		if !kept {
			p.st.Values, p.st.Errors = w.Values, nil
			p.answer(s, w.Preview)
			return
		}
		p.changed()
		p.ask(s) // the result of the input that was kept
	})
}

// leave gives up the unmasked answer (§18.3.5).
func (p *waitingPage) leave() {
	p.stop()
	if p.reveal {
		p.w, p.reveal = nil, false
	}
}

func (p *waitingPage) stop() {
	p.gen++
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
}

func (p *waitingPage) changed() {
	v := p.st.Values
	if !p.paid {
		v.Payment = p.base.Payment
	}
	p.st.Changed = v != p.base
}

// answer takes over a result that belongs to the present input.
func (p *waitingPage) answer(s *session, r wire.Preview) {
	p.st.Preview, p.st.Fresh = r, true
	if p.tidy && r.Fields["date"] == "" && r.Date != "" {
		p.st.Values.Date = r.Date
	}
	p.tidy = false
	if needs := p.st.NeedsMore(); needs != p.needs {
		if p.needs = needs; needs {
			p.st.More = true
		}
	}
	if r.Paid && !p.paid && p.st.Values.Payment == "" && r.Payment != "" { // how this sender is usually paid
		p.st.Values.Payment = r.Payment
		p.ask(s)
	}
	p.changed()
}

// ask gets the result of the present input. A newer input cancels it.
func (p *waitingPage) ask(s *session) {
	p.stop()
	p.st.Fresh = false
	if p.w == nil || !p.w.CanFile && !p.w.CanTry || !s.online() {
		return
	}
	gen := p.gen
	ctx, cancel := context.WithCancel(s.ctx)
	p.cancel = cancel
	req := wire.PreviewRequest{Values: p.st.Values}
	go func() {
		defer cancel()
		var r wire.Preview
		sh, err := s.opt.Mac.Post(ctx, p.path("/preview"), req, &r)
		s.f.post(func() {
			if gen != p.gen || s.page != sheet(p) {
				return
			}
			var no *pcapp.Refused
			switch {
			case err == nil:
				s.answered(sh)
				p.answer(s, r)
			case errors.As(err, &no) && no.Code == wire.CodeNotFound:
				s.failed(err)
			case errors.As(err, &no):
				s.message = &view.Message{Tone: wire.ToneWarning, Text: "The result could not be computed. Try again in a moment.", Retry: &view.Act{Name: view.ActReload}}
			default:
				s.connection(err)
			}
			s.f.render()
		})
	}()
}

func (p *waitingPage) input(s *session, field, value string, done bool) {
	if p.w == nil || s.running == view.ActFile {
		return
	}
	changed := setValue(&p.st.Values, field, value)
	if done && field == "date" && value != p.st.Preview.Date && p.st.Preview.Date != "" {
		p.tidy = true
	}
	if !changed {
		if p.tidy && p.st.Fresh {
			p.answer(s, p.st.Preview)
			s.f.render()
		}
		return
	}
	if field == "payment" {
		p.paid = true
	}
	delete(p.st.Errors, field)
	p.stop()
	p.st.Fresh = false
	p.changed()
	gen := p.gen
	s.after(previewPause, func() {
		if gen == p.gen && s.page == sheet(p) {
			p.ask(s)
		}
	})
	s.f.render()
}

func (p *waitingPage) view(s *session) view.Page {
	if p.w == nil {
		return view.Page{Title: "Document", Crumbs: []view.Crumb{{Text: "Dashboard", To: wire.Target{Page: wire.PageDashboard}}}}
	}
	st := p.st
	st.Running = s.running
	return view.Waiting(*p.w, s.shell, st)
}

// ended leaves an item that is done; its input is not needed any more.
func (p *waitingPage) ended(s *session, d wire.Done) {
	next := wire.Target{Page: wire.PageDashboard}
	switch {
	case d.Next != nil && d.Next.Valid():
		next = *d.Next
	case p.w != nil && wire.ReviewID(p.w.Next):
		next = wire.Target{Page: wire.PageWaiting, ID: p.w.Next}
	}
	p.stop()
	delete(s.pages, keyOf(wire.Target{Page: wire.PageWaiting, ID: p.id}))
	s.show(next, false)
}

// became finds out what happened to an action without an answer.
func (p *waitingPage) became(s *session, text string) func(context.Context) (bool, string, error) {
	version, path := p.w.Version, p.path("")
	return func(ctx context.Context) (bool, string, error) {
		var w wire.Waiting
		_, err := s.opt.Mac.Get(ctx, path, &w)
		return err == nil && w.Version != version, text, err
	}
}

func (p *waitingPage) act(s *session, a view.Act) {
	if p.w == nil {
		return
	}
	version := wire.VersionRequest{Version: p.w.Version}
	switch a.Name {
	case view.ActFile:
		if !p.st.CanFile(*p.w, s.shell) {
			return
		}
		full := p.st.Preview.Place.Full
		s.run(action{name: a.Name, path: p.path("/file"), body: wire.FileRequest{Version: p.w.Version, Values: p.st.Values, Expect: full},
			done: func(d wire.Done) { p.ended(s, d) }, refused: func(no *pcapp.Refused) bool { return p.refused(s, no) },
			probe: p.became(s, p.w.Name+" was filed as "+full+".")})
	case view.ActUnfile:
		s.run(action{name: a.Name, path: p.path("/unfile"), body: version, done: func(d wire.Done) { p.ended(s, d) },
			probe: p.became(s, p.w.Name+" was left unfiled.")})
	case view.ActReopen:
		s.run(action{name: a.Name, path: p.path("/reopen"), body: version, done: func(wire.Done) { s.reload() },
			probe: p.became(s, "The document is open again.")})
	case view.ActDelete:
		if s.running != "" || !s.online() || !s.f.ask("Delete “"+p.w.Name+"”?", "The document goes to TidySafe's bin. You can restore it from there for 30 days; then it is removed for good. "+
			"Its original in iCloud goes to the Trash of the Mac.", "Delete") {
			return
		}
		s.run(action{name: a.Name, path: p.path("/delete"), body: version, done: func(d wire.Done) { p.ended(s, d) },
			probe: p.became(s, p.w.Name+" was deleted.")})
	case view.ActReturn:
		p.toDownloads(s)
	case view.ActReset:
		p.st.Values, p.st.Errors, p.paid, p.st.More, p.needs = p.base, nil, false, false, false
		p.changed()
		p.ask(s)
		s.f.render()
	case view.ActTake:
		for _, f := range view.Taken(*p.w, p.st) {
			if a.Arg == "" || a.Arg == f.ID {
				p.input(s, f.ID, f.Value, true)
			}
		}
	case view.ActFold:
		p.st.More = !p.st.More
		s.f.render()
	case view.ActReveal:
		p.reveal = true
		s.reload()
	case view.ActSave:
		s.save("/v1/documents/"+p.w.FileID+"/original", p.w.Name, true)
	}
}

// toDownloads saves the document in Downloads, checks it, and only then lets the Mac give up its copy
// (C143). If the Mac refuses, the document is in both places, and the message says so.
func (p *waitingPage) toDownloads(s *session) {
	if s.running != "" || !s.online() || !wire.FileID(p.w.FileID) {
		return
	}
	failed := func(text string, err error) {
		s.running = ""
		s.message = &view.Message{Tone: wire.ToneWarning, Text: "Nothing was changed. " + text, Details: err.Error()}
		s.f.render()
	}
	dir, err := s.f.downloads()
	if err != nil {
		failed("The Downloads folder of this PC was not found.", err)
		return
	}
	id, version, path, probe := p.w.FileID, p.w.Version, p.path(""), p.became(s, "The document was moved back.")
	s.running = view.ActReturn
	s.message = &view.Message{Tone: wire.ToneInfo, Text: "Saving in Downloads…"}
	s.f.render()
	go func() {
		var w wire.Waiting
		var dst string
		_, err := s.opt.Mac.Get(s.ctx, path+"?reveal=1", &w) // the file gets its own name back, not the masked one
		if err == nil {
			dst, err = pcapp.SaveNew(dir, pcapp.FileName(w.Name), id, func(f io.Writer) error {
				return s.opt.Mac.Download(s.ctx, "/v1/documents/"+id+"/original", f)
			})
		}
		s.f.post(func() {
			if s.ctx.Err() != nil {
				return
			}
			if err != nil {
				s.opt.Log.Warn("window: move back to Downloads", "error", err.Error())
				var no *pcapp.Refused
				if errors.As(err, &no) {
					failed(no.Message, err)
				} else {
					failed("The Mac did not send the whole document, or it could not be saved in Downloads.", err)
				}
				return
			}
			s.running = "" // run sets it again
			if !s.online() {
				s.message = &view.Message{Tone: wire.ToneWarning, Text: "The Mac could not be reached. The document still waits there." + copyKept(dst)}
				s.f.render()
				return
			}
			s.run(action{name: view.ActReturn, path: path + "/return", body: wire.VersionRequest{Version: version}, kept: copyKept(dst),
				probe: probe,
				done: func(d wire.Done) {
					p.ended(s, d)
					s.message = &view.Message{Tone: wire.ToneOK, Text: "Moved back to Downloads: " + dst}
				}})
		})
	}()
}

func copyKept(dst string) string { return " A copy is in Downloads: " + dst }

// refused shows the messages at their fields and goes to the first one (§18.3.4).
func (p *waitingPage) refused(s *session, no *pcapp.Refused) bool {
	if no.Code != wire.CodeFields || len(no.Fields) == 0 {
		return false
	}
	p.st.Errors = no.Fields
	if p.st.NeedsMore() {
		p.st.More, p.needs = true, true
	}
	s.message = &view.Message{Tone: wire.ToneWarning, Text: no.Message}
	s.f.focus(view.FirstField(p.st.Values, p.st.Preview, no.Fields))
	return true
}

// documentPage is §18.6.5.
type documentPage struct {
	lists
	id     string
	d      *wire.Document
	reveal bool
	values wire.Values // of Confirm
	typed  bool
	errs   map[string]string
	log    bool
}

func (p *documentPage) loaded() bool { return p.d != nil }

func (p *documentPage) load(s *session) {
	path := "/v1/documents/" + p.id
	if p.reveal {
		path += "?reveal=1"
	}
	fetch(s, path, func(d wire.Document) {
		p.d = &d
		if p.Selected == nil {
			p.lists = newLists()
		}
		if d.Confirm != nil && !p.typed {
			p.values = d.Confirm.Values
		}
	})
}

func (p *documentPage) leave() {
	if p.reveal {
		p.d, p.reveal = nil, false
	}
}

func (p *documentPage) view(s *session) view.Page {
	if p.d == nil {
		return view.Page{Title: "Document", Crumbs: []view.Crumb{{Text: "Documents", To: wire.Target{Page: wire.PageDocuments}}}}
	}
	return view.Document(*p.d, s.shell, view.DocumentState{ListState: p.state(s), Values: p.values, Errors: p.errs, Log: p.log})
}

func (p *documentPage) input(s *session, field, value string, _ bool) {
	if p.d == nil {
		return
	}
	if t, ok := strings.CutPrefix(field, inputSelect); ok {
		p.Selected[t] = value
	} else if setValue(&p.values, field, value) {
		p.typed = true
		delete(p.errs, field)
	} else {
		return
	}
	s.f.render()
}

func (p *documentPage) act(s *session, a view.Act) {
	if p.d == nil {
		return
	}
	path, version := "/v1/documents/"+p.id, p.d.Version
	became := func(text string) func(context.Context) (bool, string, error) {
		return func(ctx context.Context) (bool, string, error) {
			var d wire.Document
			_, err := s.opt.Mac.Get(ctx, path, &d)
			return err == nil && d.Version != version, text, err
		}
	}
	switch a.Name {
	case view.ActFold:
		p.log = !p.log
		s.f.render()
	case view.ActReveal:
		p.reveal = true
		s.reload()
	case view.ActSave:
		s.save(path+"/original", p.d.Name, true)
	case view.ActCorrect:
		s.run(action{name: a.Name, path: path + "/correct", body: wire.VersionRequest{Version: version}, probe: became("The document is back in review."),
			done: func(d wire.Done) {
				if d.Next != nil {
					s.show(*d.Next, true)
					return
				}
				s.reload()
			}})
	case view.ActRestore:
		s.run(action{name: a.Name, path: path + "/restore", body: wire.VersionRequest{Version: version}, probe: became("The document waits for you again."),
			done: func(d wire.Done) {
				if d.Next != nil {
					s.show(*d.Next, true)
					return
				}
				s.reload()
			}})
	case view.ActConfirm:
		s.run(action{name: a.Name, path: path + "/confirm", body: wire.ConfirmRequest{Version: version, Values: p.values}, probe: became("The document is confirmed."),
			done: func(wire.Done) { p.typed, p.errs = false, nil; s.reload() },
			refused: func(no *pcapp.Refused) bool {
				if no.Code != wire.CodeFields || len(no.Fields) == 0 {
					return false
				}
				p.errs = no.Fields
				s.message = &view.Message{Tone: wire.ToneWarning, Text: no.Message}
				s.f.focus(view.FirstField(p.values, wire.Preview{}, no.Fields))
				return true
			}})
	}
}

// picture loads a page image. It is dropped when the page of the window was left meanwhile.
func (s *session) picture(path string, set func(img image.Image)) {
	ctx, at := s.pageCtx, s.at
	go func() {
		select {
		case s.pictures <- struct{}{}: // two at once, so that the page's other requests get through
			defer func() { <-s.pictures }()
		case <-ctx.Done():
			return
		}
		if ctx.Err() != nil { // the page was left and a place got free: select takes either
			return
		}
		img, err := s.opt.Mac.Image(ctx, path)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			s.opt.Log.Warn("window: page image", "page", at.Page, "error", err.Error())
			img = nil
		} else {
			img = shrink(img)
		}
		s.f.post(func() {
			if ctx.Err() == nil {
				set(img)
			}
		})
	}()
}

// maxPicture is the longer side of a page image that is kept: enough for 200 % on a large screen.
const maxPicture = 2800

// shrink makes a very large image smaller, so that five pages stay within the limit of §18.10.
func shrink(img image.Image) image.Image {
	b := img.Bounds()
	f := (max(b.Dx(), b.Dy()) + maxPicture - 1) / maxPicture
	if f <= 1 {
		return img
	}
	out := image.NewRGBA(image.Rect(0, 0, max(b.Dx()/f, 1), max(b.Dy()/f, 1)))
	for y := range out.Rect.Dy() {
		for x := range out.Rect.Dx() {
			out.Set(x, y, img.At(b.Min.X+x*f, b.Min.Y+y*f))
		}
	}
	return out
}
