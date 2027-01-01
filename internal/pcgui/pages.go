package pcgui

import (
	"context"
	"errors"
	"io"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/pcapp"
	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/wire"
)

// newRulePage is §18.6.4.
type newRulePage struct {
	id     string
	d      *wire.RuleDraft
	st     view.NewRuleState
	typed  bool
	reveal bool
	gen    int
}

func (p *newRulePage) loaded() bool { return p.d != nil }

func (p *newRulePage) path(more string) string {
	path := "/v1/waiting/" + p.id + "/rule" + more
	if p.reveal {
		path += "?reveal=1"
	}
	return path
}

func (p *newRulePage) load(s *session) {
	fetch(s, p.path(""), func(d wire.RuleDraft) {
		if p.d = &d; p.typed {
			p.st.Stale = true
			return
		}
		p.take(d)
	})
}

// take shows a draft of the Mac with its check.
func (p *newRulePage) take(d wire.RuleDraft) {
	p.d = &d
	p.st.Values, p.st.Order, p.st.Errors = d.Values, strconv.Itoa(d.Values.Order), d.Fields
	p.st.Stale, p.st.Accept = false, false
}

func (p *newRulePage) leave() {
	p.gen++
	if p.reveal {
		p.d, p.reveal = nil, false
	}
}

func (p *newRulePage) view(s *session) view.Page {
	if p.d == nil {
		return view.Page{Title: "Create a rule", Crumbs: []view.Crumb{{Text: "Dashboard", To: wire.Target{Page: wire.PageDashboard}}}}
	}
	st := p.st
	st.Running = s.running
	return view.NewRule(*p.d, s.shell, st)
}

func (p *newRulePage) input(s *session, field, value string, _ bool) {
	if p.d == nil || s.running != "" {
		return
	}
	v := &p.st.Values
	changed := false
	set := func(to *string) { changed, *to = *to != value, value }
	switch {
	case field == view.InputAccept:
		p.st.Accept = value != ""
		s.f.render()
		return
	case field == "category":
		set(&v.Category)
	case field == "sender":
		set(&v.Sender)
	case field == "order":
		set(&p.st.Order)
	case strings.HasPrefix(field, view.InputUse):
		key := strings.TrimPrefix(field, view.InputUse)
		if on := value != ""; on != slices.Contains(v.Use, key) {
			changed = true
			v.Use = slices.DeleteFunc(slices.Clone(v.Use), func(k string) bool { return k == key })
			if on {
				v.Use = append(v.Use, key)
			}
		}
	case strings.HasPrefix(field, view.InputPhrase):
		i, err := strconv.Atoi(strings.TrimPrefix(field, view.InputPhrase))
		if err != nil || i < 0 || i >= max(p.d.MaxPhrases, 1) {
			return
		}
		v.Phrases = slices.Clone(v.Phrases)
		for len(v.Phrases) <= i {
			v.Phrases = append(v.Phrases, "")
		}
		set(&v.Phrases[i])
		field = "phrase" + strconv.Itoa(i)
	}
	if !changed {
		return
	}
	delete(p.st.Errors, field)
	delete(p.st.Errors, "conditions")
	p.typed, p.st.Stale, p.st.Accept = true, true, false
	s.f.render()
}

// values are the rule as it is sent; an order that is no number is reported at its field.
func (p *newRulePage) values(s *session) (wire.RuleValues, bool) {
	v := p.st.Values
	n, err := strconv.Atoi(strings.TrimSpace(p.st.Order))
	if err != nil || n < 0 || n > 10000 {
		p.st.Errors = map[string]string{"order": "a number from 0 to 10000"}
		s.f.focus("order")
		s.f.render()
		return v, false
	}
	v.Order = n
	v.Phrases = slices.DeleteFunc(slices.Clone(v.Phrases), func(t string) bool { return strings.TrimSpace(t) == "" })
	return v, true
}

func (p *newRulePage) act(s *session, a view.Act) {
	if p.d == nil {
		return
	}
	switch a.Name {
	case view.ActFold:
		p.st.More = !p.st.More
		s.f.render()
	case view.ActReveal:
		p.reveal = true
		if p.d.Check == nil && !p.typed {
			s.reload()
			return
		}
		p.check(s)
	case view.ActCheckRule:
		p.check(s)
	case view.ActCreateRule:
		v, ok := p.values(s)
		if !ok || !p.st.CanCreate(*p.d, s.shell) {
			return
		}
		id := p.d.Check.RuleID
		s.run(action{name: a.Name, path: "/v1/waiting/" + p.id + "/rule", body: wire.RuleRequest{Rule: v, Accept: p.st.Accept},
			done: func(d wire.Done) {
				delete(s.pages, keyOf(s.at))
				next := wire.Target{Page: wire.PageRules}
				if d.Next != nil && d.Next.Valid() {
					next = *d.Next
				}
				s.show(next, false)
			},
			refused: func(no *pcapp.Refused) bool { return p.refused(s, no) },
			probe: func(ctx context.Context) (bool, string, error) {
				var r wire.Rule
				_, err := s.opt.Mac.Get(ctx, "/v1/rules/"+id, &r)
				return err == nil, "The rule " + id + " is in force.", err
			}})
	}
}

func (p *newRulePage) refused(s *session, no *pcapp.Refused) bool {
	if no.Code != wire.CodeFields || len(no.Fields) == 0 {
		return false
	}
	p.st.Errors, p.st.Stale = no.Fields, true
	s.message = &view.Message{Tone: wire.ToneWarning, Text: no.Message}
	for _, f := range []string{"phrase0", "phrase1", "phrase2", "phrase3", "category", "sender", "order"} {
		if no.Fields[f] != "" {
			s.f.focus(strings.Replace(f, "phrase", view.InputPhrase, 1))
			break
		}
	}
	return true
}

// check asks what the rule on the left would do. It changes nothing.
func (p *newRulePage) check(s *session) {
	v, ok := p.values(s)
	if !ok || s.running != "" || !s.online() {
		return
	}
	s.running, s.message = view.ActCheckRule, nil
	p.gen++
	gen := p.gen
	s.f.render()
	path := p.path("/check")
	go func() {
		var d wire.RuleDraft
		sh, err := s.opt.Mac.Post(s.ctx, path, wire.RuleRequest{Rule: v}, &d)
		s.f.post(func() {
			s.running = ""
			if gen != p.gen {
				s.f.render()
				return
			}
			var no *pcapp.Refused
			switch {
			case err == nil:
				s.answered(sh)
				p.take(d)
			case errors.As(err, &no):
				if !p.refused(s, no) {
					s.refusal(no, action{name: view.ActCheckRule})
				}
			default:
				s.connection(err)
			}
			s.f.render()
		})
	}()
}

// plainPage is a page the user only reads: rules, a rule and the settings.
type plainPage[T any] struct {
	lists
	path   string
	title  string
	crumbs []view.Crumb
	d      *T
	reveal bool
	sort   wire.Sorted
	show   func(T, view.ListState) view.Page
	order  func(T) wire.Sorted // the order the Mac used; nil = nothing to sort
}

func (p *plainPage[T]) loaded() bool { return p.d != nil }

func (p *plainPage[T]) load(s *session) {
	q := url.Values{}
	if p.reveal {
		q.Set("reveal", "1")
	}
	sortQuery(q, p.sort)
	fetch(s, query(p.path, q), func(d T) {
		p.d = &d
		if p.order != nil {
			p.sort = p.order(d)
		}
		if p.Selected == nil {
			p.lists = newLists()
		}
	})
}

func (p *plainPage[T]) leave() {
	if p.reveal {
		p.d, p.reveal = nil, false
	}
}

func (p *plainPage[T]) mayRefresh(*session) bool { return !p.reveal }

func (p *plainPage[T]) view(s *session) view.Page {
	if p.d == nil {
		return view.Page{Title: p.title, Crumbs: p.crumbs}
	}
	return p.show(*p.d, p.state(s))
}

func (p *plainPage[T]) act(s *session, a view.Act) {
	if a.Name == view.ActReveal {
		p.reveal = true
		s.reload()
	}
}

func (p *plainPage[T]) input(s *session, field, value string, _ bool) {
	if t, ok := strings.CutPrefix(field, inputSelect); ok && p.Selected != nil {
		p.Selected[t] = value
		s.f.render()
	}
	if strings.HasPrefix(field, inputSort) && p.order != nil {
		p.sort = sortedBy(p.sort, value)
		s.reload()
	}
}

// logPage is §18.6.6, both views.
type logPage[T any] struct {
	filterPage
	path string
	d    *T
	show func(T, wire.ListFilter, view.ListState) view.Page
	at   func(T) (wire.ListFilter, wire.Pages)
	took func(*session, T) // after each answer, nil = nothing to do
}

func (p *logPage[T]) loaded() bool { return p.d != nil }

func (p *logPage[T]) load(s *session) {
	q := p.query()
	pageQuery(q, "page", p.n)
	fetch(s, query(p.path, q), func(d T) {
		p.d = &d
		p.sorted(p.at(d))
		if p.took != nil {
			p.took(s, d)
		}
	})
}

func (p *logPage[T]) mayRefresh(*session) bool { return p.n <= 1 && p.typed == 0 }

func (p *logPage[T]) view(s *session) view.Page {
	var d T
	if p.d != nil {
		d = *p.d
	}
	return p.show(d, p.filter, p.state(s))
}

func (p *logPage[T]) act(s *session, a view.Act) { p.actList(s, a) }

// overviewPage is the Overview of the Log. What the Dashboard announced is bold until the user leaves the
// page, and counts as seen once it was shown (C243).
type overviewPage struct {
	logPage[wire.Log]
	fresh map[int64]bool // new entries shown on this visit
	sent  int64          // the Mac knows that they were seen up to here
}

func newOverviewPage() *overviewPage {
	p := &overviewPage{fresh: map[int64]bool{}}
	p.path, p.took = "/v1/log", p.shown
	p.show = func(d wire.Log, f wire.ListFilter, s view.ListState) view.Page { return view.Log(d, f, s, p.fresh) }
	p.at = func(d wire.Log) (wire.ListFilter, wire.Pages) { return d.Filter, d.At }
	return p
}

func (p *overviewPage) leave() { p.fresh = map[int64]bool{} }

// shown tells the Mac when every new entry has been on the page. One that a filter hides, or that is on
// another page, stays announced.
func (p *overviewPage) shown(s *session, d wire.Log) {
	for _, r := range d.Rows {
		if slices.Contains(d.New, r.Seq) {
			p.fresh[r.Seq] = true
		}
	}
	if len(d.New) == 0 || slices.ContainsFunc(d.New, func(seq int64) bool { return !p.fresh[seq] }) {
		return
	}
	to := slices.Max(d.New)
	if to <= p.sent {
		return
	}
	p.sent = to
	go func() {
		_, err := s.opt.Mac.Post(s.ctx, "/v1/seen", wire.Seen{ToSeq: to, Log: true}, new(wire.Done))
		s.f.post(func() {
			if s.ctx.Err() != nil {
				return
			}
			if err != nil { // the Dashboard still announces them; the next look at the Log tries again
				s.opt.Log.Warn("window: log not marked as seen", "error", err.Error())
				p.sent = 0
				return
			}
			b, ok := s.pages[keyOf(wire.Target{Page: wire.PageDashboard})].(*dashboardPage)
			if !ok || b.d == nil {
				return
			}
			if s.page == sheet(b) { // the user was faster than the Mac
				s.refresh()
				return
			}
			b.d.Changes = 0 // what it shows until it is loaded again
		})
	}()
}

// newPage makes the pages of rules, settings and log.
func newPage(t wire.Target) sheet {
	switch t.Page {
	case view.PageNewRule:
		return &newRulePage{id: t.ID}
	case wire.PageRules:
		return &plainPage[wire.Rules]{path: "/v1/rules", title: "Rules", show: view.Rules, order: func(d wire.Rules) wire.Sorted { return d.Sorted }}
	case wire.PageRule:
		return &plainPage[wire.Rule]{path: "/v1/rules/" + t.ID, title: "Rule " + t.ID, crumbs: []view.Crumb{{Text: "Rules", To: wire.Target{Page: wire.PageRules}}}, show: view.Rule}
	case wire.PageSettings:
		return &plainPage[wire.Settings]{path: "/v1/settings", title: "Settings", show: view.Settings, order: func(d wire.Settings) wire.Sorted { return d.Sorted }}
	case view.PagePC:
		return pcPage{}
	case wire.PageLog:
		return newOverviewPage()
	case wire.PageTechnical:
		return &logPage[wire.Technical]{path: "/v1/log/technical", show: view.Technical, at: func(d wire.Technical) (wire.ListFilter, wire.Pages) { return d.Filter, d.At }}
	}
	return nil
}

// known reports whether t is a place of the window: one the Mac may name, a new rule, or the settings of this PC.
func known(t wire.Target) bool {
	return t.Valid() || t.Page == view.PageNewRule && wire.ReviewID(t.ID) || t.Page == view.PagePC && t.ID == ""
}

// save writes a file of the Mac where the user wants it (§18.7).
func (s *session) save(path, name string, untrusted bool) {
	if s.running != "" || !s.online() {
		return
	}
	dst, ok := s.f.saveAs(pcapp.FileName(name))
	if !ok {
		return
	}
	s.running = view.ActSave
	s.message = &view.Message{Tone: wire.ToneInfo, Text: "Saving " + filepath.Base(dst) + "…"}
	s.f.render()
	go func() {
		err := pcapp.SaveFile(dst, untrusted, func(w io.Writer) (time.Time, error) { return s.opt.Mac.Download(s.ctx, path, w) })
		s.f.post(func() {
			s.running = ""
			var no *pcapp.Refused
			switch {
			case err == nil:
				s.message = &view.Message{Tone: wire.ToneOK, Text: "Saved as " + dst + "."}
			case errors.As(err, &no):
				s.message = &view.Message{Tone: wire.ToneWarning, Text: "Nothing was saved. " + no.Message}
			default:
				s.opt.Log.Warn("window: save", "error", err.Error())
				s.message = &view.Message{Tone: wire.ToneWarning, Text: "Nothing was saved. The Mac did not send the whole file, or the folder cannot be written.", Details: err.Error()}
			}
			s.f.render()
		})
	}()
}

// openFolder shows a document in Explorer. The path comes from the Mac, so it is checked, and the user
// agrees once to an archive on a server: opening it can make Windows log in there. A drive letter leads only
// where the user has connected it (§18.7, C207).
func (s *session) openFolder(root, full string) {
	refuse := func(text string) {
		s.message = &view.Message{Tone: wire.ToneWarning, Text: text}
		s.f.render()
	}
	if pcapp.BelowArchive(root, full) != nil {
		s.opt.Log.Warn("window: folder not opened: the path is not below the archive")
		refuse("This folder cannot be opened. The path from the Mac is not a path of the archive on this PC.")
		return
	}
	if strings.HasPrefix(root, `\\`) && s.opt.App.Settings().ArchiveFolder != root {
		if !s.f.ask("Open folders below “"+root+"”?", "TidySafe on the Mac says that this is your archive on this PC. Agree only if you know this folder. TidySafe asks again if the Mac names another one.", "Open") {
			return
		}
		if err := s.opt.App.SetArchiveFolder(root); err != nil {
			s.opt.Log.Error("window: archive folder", "error", err.Error())
		}
	}
	go func() {
		err := s.f.openFolder(full)
		s.f.post(func() {
			if err != nil {
				s.opt.Log.Warn("window: open folder", "error", err.Error())
				refuse("The document was not found there. Is the archive connected on this PC?")
			}
		})
	}()
}
