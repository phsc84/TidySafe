package pcgui

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/wire"
)

// dashboardPage is §18.6.1.
type dashboardPage struct {
	lists
	d       *wire.Dashboard
	waiting int // pages
	news    int
}

func (p *dashboardPage) loaded() bool { return p.d != nil }

func (p *dashboardPage) load(s *session) {
	q := url.Values{}
	pageQuery(q, "waiting_page", p.waiting)
	pageQuery(q, "page", p.news)
	if p.news > 1 && p.d != nil {
		q.Set("to", strconv.FormatInt(p.d.To, 10)) // the next pages of the same range
	}
	fetch(s, query("/v1/dashboard", q), func(d wire.Dashboard) {
		p.d, p.waiting, p.news = &d, d.WaitingAt.Page, d.NewAt.Page
		if p.Selected == nil {
			p.lists = newLists()
		}
		keep := map[string]bool{} // what was filed meanwhile is not checked any more
		for _, i := range view.CheckedItems(d, p.Checked) {
			keep[i.ID] = true
		}
		p.Checked = keep
	})
}

// mayRefresh: not while rows are checked.
func (p *dashboardPage) mayRefresh(*session) bool { return len(p.Checked) == 0 && p.news <= 1 }

func (p *dashboardPage) view(s *session) view.Page {
	if p.d == nil {
		return view.Page{Title: "Dashboard", Desc: "What needs you, and what is new."}
	}
	return view.Dashboard(*p.d, s.shell, p.state(s))
}

func (p *dashboardPage) act(s *session, a view.Act) {
	if p.d == nil {
		return
	}
	switch a.Name {
	case view.ActPage:
		switch list, n := pageArg(a.Arg); list {
		case "waiting_page":
			p.waiting, p.Checked = n, map[string]bool{}
		case "new_page":
			p.news = n
		}
		s.reload()
	case view.ActSeen:
		to := p.d.To
		s.run(action{name: view.ActSeen, path: "/v1/seen", body: wire.Seen{ToSeq: to},
			done: func(wire.Done) { p.news = 1; s.message = nil; s.reload() },
			probe: func(ctx context.Context) (bool, string, error) {
				var d wire.Dashboard
				_, err := s.opt.Mac.Get(ctx, "/v1/dashboard", &d)
				return d.From >= to, "", err
			}})
	case view.ActLook:
		s.run(action{name: view.ActLook, path: "/v1/uploads/look", body: struct{}{},
			done:  func(wire.Done) { p.Looking = true; p.follow(s, p.d.NewAt.Total, s.opt.Now().Add(followFor)) },
			probe: func(context.Context) (bool, string, error) { return true, "", nil }})
	case view.ActApprove:
		items := view.CheckedItems(*p.d, p.Checked)
		if len(items) == 0 {
			return
		}
		s.run(action{name: view.ActApprove, path: "/v1/waiting/approve", body: wire.ApproveRequest{Items: items},
			done: func(wire.Done) { p.Checked = map[string]bool{}; p.waiting = 1; s.reload() },
			probe: func(ctx context.Context) (bool, string, error) {
				last := items[len(items)-1] // they are filed one after the other
				var w wire.Waiting
				_, err := s.opt.Mac.Get(ctx, "/v1/waiting/"+last.ID, &w)
				return w.Version != last.Version, "The selected documents were filed.", err
			}})
	}
}

// After *Check for uploads* the page looks more often than usual (C236).
const (
	followEvery = 2 * time.Second
	followFor   = 90 * time.Second
)

// follow loads the page until there is a new document, or the time is up.
func (p *dashboardPage) follow(s *session, had int, until time.Time) {
	if p.d.NewAt.Total != had {
		p.Looking, s.message = false, nil
		s.f.render()
		return
	}
	if s.page != sheet(p) || !s.opt.Now().Before(until) {
		p.Looking = false
		if s.page == sheet(p) {
			s.message = &view.Message{Tone: wire.ToneInfo, Text: "No new document yet. iCloud may still be uploading it; it will appear here by itself."}
		}
		s.f.render()
		return
	}
	s.refresh()
	s.after(followEvery, func() { p.follow(s, had, until) })
}

func (p *dashboardPage) input(s *session, field, value string, _ bool) {
	if p.Selected == nil {
		return
	}
	switch {
	case strings.HasPrefix(field, inputSelect):
		p.Selected[strings.TrimPrefix(field, inputSelect)] = value
	case strings.HasPrefix(field, inputCheck):
		id := strings.TrimPrefix(field, inputCheck)
		if value == "" {
			delete(p.Checked, id)
		} else {
			p.Checked[id] = true
		}
	default:
		return
	}
	s.f.render()
}

// filterPage is what the pages with filters share.
type filterPage struct {
	lists
	filter wire.ListFilter
	n      int // the page
	typed  int // the last input; older pauses are over
}

func (p *filterPage) setFilters(with map[string]string) {
	p.filter, p.n = wire.ListFilter{}, 1
	for k, v := range with {
		p.set(k, v)
	}
}

// set changes a filter and reports whether it is another value.
func (p *filterPage) set(name, value string) bool {
	f := map[string]*string{"from": &p.filter.From, "to": &p.filter.To, "result": &p.filter.Result, "method": &p.filter.Method,
		"category": &p.filter.Category, "event": &p.filter.Event, "file": &p.filter.File, "q": &p.filter.Q}[name]
	if f == nil || *f == value {
		return false
	}
	*f = value
	return true
}

func (p *filterPage) query() url.Values {
	q := url.Values{}
	f := p.filter
	for k, v := range map[string]string{"from": f.From, "to": f.To, "result": f.Result, "method": f.Method, "category": f.Category,
		"event": f.Event, "file": f.File, "q": f.Q} {
		if v = strings.TrimSpace(v); v != "" {
			q.Set(k, v)
		}
	}
	sortQuery(q, wire.Sorted{Sort: f.Sort, Desc: f.Desc})
	return q
}

func sortQuery(q url.Values, o wire.Sorted) {
	if o.Sort != "" {
		q.Set("sort", o.Sort)
		q.Set("desc", map[bool]string{true: "1", false: "0"}[o.Desc])
	}
}

// sortedBy is the order after a click on a column: the same column again turns the direction.
func sortedBy(o wire.Sorted, column string) wire.Sorted {
	if o.Sort == column {
		return wire.Sorted{Sort: column, Desc: !o.Desc}
	}
	return wire.Sorted{Sort: column, Desc: slices.Contains([]string{"arrived", "date", "time", "last_used", "used", "active"}, column)}
}

// sorted takes over the order the Mac used.
func (p *filterPage) sorted(f wire.ListFilter, at wire.Pages) {
	p.filter.Sort, p.filter.Desc, p.n = f.Sort, f.Desc, at.Page
	if p.Selected == nil {
		p.lists = newLists()
	}
}

// actList handles the actions and inputs of every list; it reports whether it was one of them.
func (p *filterPage) actList(s *session, a view.Act) bool {
	switch a.Name {
	case view.ActPage:
		_, p.n = pageArg(a.Arg)
	case view.ActClear:
		sort, desc := p.filter.Sort, p.filter.Desc
		p.filter, p.n = wire.ListFilter{Sort: sort, Desc: desc}, 1
	default:
		return false
	}
	s.reload()
	s.f.render()
	return true
}

func (p *filterPage) input(s *session, field, value string, done bool) {
	switch {
	case strings.HasPrefix(field, inputSelect):
		if p.Selected != nil {
			p.Selected[strings.TrimPrefix(field, inputSelect)] = value
			s.f.render()
		}
		return
	case strings.HasPrefix(field, inputSort):
		o := sortedBy(wire.Sorted{Sort: p.filter.Sort, Desc: p.filter.Desc}, value)
		p.filter.Sort, p.filter.Desc = o.Sort, o.Desc
		p.n = 1
		s.reload()
		return
	}
	changed := p.set(field, value)
	if changed {
		p.typed++
	} else if !done || p.typed == 0 {
		return
	}
	text := field == "q" || field == "file" || field == "from" || field == "to"
	apply := func() { p.typed, p.n = 0, 1; s.reload(); s.f.render() }
	switch {
	case !text || done:
		apply()
	case field == "q" || field == "file" || value == "" || len(value) == len("2026-12-23"): // half a date is no filter yet
		typed := p.typed
		s.after(typingPause, func() {
			if typed == p.typed {
				apply()
			}
		})
	}
}

// documentsPage is §18.6.2.
type documentsPage struct {
	filterPage
	d *wire.Documents
}

func newDocumentsPage() *documentsPage { return &documentsPage{} }

func (p *documentsPage) loaded() bool { return p.d != nil }

func (p *documentsPage) load(s *session) {
	q := p.query()
	pageQuery(q, "page", p.n)
	fetch(s, query("/v1/documents", q), func(d wire.Documents) {
		p.d = &d
		p.sorted(d.Filter, d.At)
	})
}

func (p *documentsPage) view(s *session) view.Page {
	if p.d == nil {
		return view.Documents(wire.Documents{}, p.filter, p.state(s))
	}
	return view.Documents(*p.d, p.filter, p.state(s))
}

func (p *documentsPage) act(s *session, a view.Act) {
	if a.Name == view.ActCSV {
		s.save(query("/v1/documents.csv", p.query()), "tidysafe-documents.csv", false)
		return
	}
	p.actList(s, a)
}

// pageArg reads "<list>:<page>".
func pageArg(arg string) (list string, n int) {
	for i := len(arg) - 1; i > 0; i-- {
		if arg[i] == ':' {
			n, _ = strconv.Atoi(arg[i+1:])
			return arg[:i], max(n, 1)
		}
	}
	return arg, 1
}

func query(path string, q url.Values) string {
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

func pageQuery(q url.Values, name string, n int) {
	if n > 1 {
		q.Set(name, strconv.Itoa(n))
	}
}
