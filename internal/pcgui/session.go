package pcgui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"log/slog"
	"net/url"
	"strconv"
	"time"

	"github.com/phsc84/tidysafe/internal/pcapp"
	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/wire"
)

// Times of §18.4 and §18.3.4.
const (
	loadingAfter = 300 * time.Millisecond
	offlineAfter = 5 * time.Second
	typingPause  = 400 * time.Millisecond
	previewPause = 200 * time.Millisecond
	probeEvery   = 5 * time.Second
	probeFor     = 2 * time.Minute
)

// Mac is the API as the window uses it: *pcapp.Client.
type Mac interface {
	Get(ctx context.Context, path string, v any) (wire.Shell, error)
	Post(ctx context.Context, path string, body, v any) (wire.Shell, error)
	Image(ctx context.Context, path string) (image.Image, error)
	Download(ctx context.Context, path string, w io.Writer) error
}

// App is what the window needs from the resident app: *pcapp.App with its supervisor.
type App interface {
	Link() pcapp.Link
	Watch(f func())
	Unanswered()
	Place() *pcapp.WindowPlace
	SetPlace(p pcapp.WindowPlace)
	Columns(table string, n int) []int
	SetColumns(table string, w []int)
	ArchiveFolder() string
	SetArchiveFolder(root string) error
}

// Options are the other parts.
type Options struct {
	App       App
	Mac       Mac
	Reconnect func()
	// Maintain opens the maintenance window (§20.3.1).
	Maintain func(Request)
	Log      *slog.Logger
	Now      func() time.Time
}

// front is the window as the session sees it. Its methods run on the window's thread, except post.
type front interface {
	// post runs f on the window's thread.
	post(f func())
	// render shows what screen returns now.
	render()
	copy(text string)
	ask(title, text, yes string) bool
	saveAs(name string) (path string, ok bool)
	// downloads is the Downloads folder of the user.
	downloads() (string, error)
	// openFolder shows a file selected in Explorer. It runs beside the window's thread.
	openFolder(path string) error
	// focus goes to a field with the next render.
	focus(field string)
}

// sheet is a page with its state. It is kept until the window is closed (§18.4).
type sheet interface {
	// load asks the Mac for the page.
	load(s *session)
	loaded() bool
	view(s *session) view.Page
	// act handles an action of the page, input a value the user has entered; done is set when the field
	// is left or Enter pressed.
	act(s *session, a view.Act)
	input(s *session, field, value string, done bool)
}

// leaver is a page that has something to give back when it is left.
type leaver interface{ leave() }

// refresher is a page that loads again by itself while it is shown.
type refresher interface{ mayRefresh(s *session) bool }

// session is what the window does: it knows the page, asks the Mac and carries out actions. All of it
// belongs to the window's thread; answers come back through post.
type session struct {
	opt  Options
	f    front
	ctx  context.Context
	stop context.CancelFunc

	at      wire.Target
	page    sheet
	back    []wire.Target
	pages   map[string]sheet
	shell   wire.Shell
	known   bool // shell is set
	message *view.Message
	unread  *view.Message // the message that a page could not be loaded: it goes when one is
	running string        // the action that runs

	loadGen int                  // the last request for a page; older answers are dropped
	times   map[string]time.Time // when a page was loaded, by key
	loading bool                 // for longer than loadingAfter
	silent  time.Time            // since when the Mac does not answer although the tunnel is up
	version view.Link            // MacOlder or MacNewer, else Up
	link    pcapp.Link
	open    bool // a menu, a dialog or a drag: nothing moves below the user
	checked time.Time
	every   time.Duration // probeEvery; tests are faster

	pageCtx  context.Context // until another page is shown
	pageStop context.CancelFunc
	pictures chan struct{}
}

func newSession(opt Options, f front) *session {
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.Log == nil {
		opt.Log = slog.New(slog.DiscardHandler)
	}
	s := &session{opt: opt, f: f, pages: map[string]sheet{}, times: map[string]time.Time{}, every: probeEvery}
	s.ctx, s.stop = context.WithCancel(context.Background())
	s.pageCtx, s.pageStop = context.WithCancel(s.ctx)
	s.pictures = make(chan struct{}, 2)
	s.link = opt.App.Link()
	return s
}

// start shows the first page and follows the connection.
func (s *session) start() {
	s.opt.App.Watch(func() { s.f.post(s.linkChanged) })
	s.show(wire.Target{Page: wire.PageDashboard}, false)
}

func (s *session) close() {
	s.opt.App.Watch(nil)
	s.stop()
	if l, ok := s.page.(leaver); ok {
		l.leave()
	}
}

// screen is everything the window shows.
type screen struct {
	key    string // of the page: scroll position and selection belong to it
	nav    int
	page   view.Page
	middle string // instead of the page
	bar    *view.Bar
	shell  wire.Shell
	known  bool
	online bool
}

func (s *session) screen() screen {
	c := screen{key: keyOf(s.at), nav: view.NavOf(s.at.Page), page: s.page.view(s), shell: s.shell, known: s.known, online: s.online()}
	link, since := s.state()
	loaded := time.Time{}
	if s.page.loaded() {
		loaded = s.loadedAt()
	} else {
		c.page.Blocks, c.page.Walk = nil, nil
		if link != view.Up || s.loading {
			c.middle = view.Middle(link)
		}
	}
	c.bar = view.BarOf(view.BarInput{Link: link, Since: since, Cause: s.link.Cause, Loaded: loaded, Stopped: s.shell.Stopped, Message: s.message})
	return c
}

// state is the connection as the bar shows it.
func (s *session) state() (view.Link, time.Time) {
	switch s.link.State {
	case pcapp.LinkConnecting:
		return view.Connecting, time.Time{}
	case pcapp.LinkOffline:
		return view.Offline, s.link.Since
	case pcapp.LinkDaemonDown:
		return view.DaemonDown, s.link.Since
	case pcapp.LinkBlocked:
		return view.Blocked, time.Time{}
	case pcapp.LinkError:
		return view.Broken, time.Time{}
	}
	if s.version != view.Up {
		return s.version, time.Time{}
	}
	if !s.silent.IsZero() {
		return view.Offline, s.silent
	}
	return view.Up, time.Time{}
}

func (s *session) online() bool { l, _ := s.state(); return l == view.Up }

// linkChanged follows the connection: when it is back, or there is something new, the page is loaded
// again (§18.4).
func (s *session) linkChanged() {
	old := s.link
	s.link = s.opt.App.Link()
	switch {
	case s.link.State == pcapp.LinkUp && (old.State != pcapp.LinkUp || s.link.Mac != old.Mac):
		s.silent, s.version = time.Time{}, view.Up
		s.reload()
	case s.link.State == pcapp.LinkUp && s.link.Tail != old.Tail:
		if !s.silent.IsZero() {
			s.reload()
			break
		}
		s.refresh()
	}
	s.f.render()
}

func (s *session) loadedAt() time.Time { return s.times[keyOf(s.at)] }

func keyOf(t wire.Target) string { return t.Page + "/" + t.ID }

// newSheet is replaced step by step by the pages of §18.6.
func newSheet(t wire.Target) sheet {
	switch t.Page {
	case wire.PageDashboard:
		return &dashboardPage{}
	case wire.PageDocuments:
		return newDocumentsPage()
	case wire.PageBin:
		return &binPage{}
	case wire.PageWaiting:
		return &waitingPage{id: t.ID}
	case wire.PageDocument:
		return &documentPage{id: t.ID}
	}
	return newPage(t)
}

// show goes to a place. An unknown one is ignored (§18.9).
func (s *session) show(t wire.Target, remember bool) {
	if !known(t) {
		return
	}
	p := s.pages[keyOf(t)]
	if p == nil {
		if p = newSheet(t); p == nil {
			return
		}
		s.pages[keyOf(t)] = p
	}
	if s.page != nil {
		if l, ok := s.page.(leaver); ok && p != s.page {
			l.leave()
		}
		if remember && keyOf(s.at) != keyOf(t) {
			s.back = append(s.back, s.at)
		}
	}
	if fl, ok := p.(interface{ setFilters(map[string]string) }); ok && len(t.With) > 0 {
		fl.setFilters(t.With)
	}
	t.With = nil
	if p != s.page {
		s.pageStop()
		s.pageCtx, s.pageStop = context.WithCancel(s.ctx)
	}
	s.at, s.page = t, p
	s.reload()
	s.f.render()
}

// goTo is a step of the user: the message of the last action goes.
func (s *session) goTo(t wire.Target) {
	s.message = nil
	s.show(t, true)
}

// goBack is Alt+Left.
func (s *session) goBack() {
	if n := len(s.back); n > 0 {
		t := s.back[n-1]
		s.back = s.back[:n-1]
		s.message = nil
		s.show(t, false)
	}
}

// reload asks the Mac for the page again.
func (s *session) reload() {
	s.loadGen++ // an answer on its way is not for this page any more
	s.loading = false
	if s.link.State != pcapp.LinkUp {
		return
	}
	s.page.load(s)
}

// refresh does so by itself: not while the user is in the middle of something (§18.6.1).
func (s *session) refresh() {
	if r, ok := s.page.(refresher); ok && !s.open && s.running == "" && r.mayRefresh(s) {
		s.reload()
	}
}

// tick is called every few seconds while the window is visible.
func (s *session) tick() {
	every := time.Duration(s.shell.Refresh) * time.Second
	if every > 0 && !s.loadedAt().IsZero() && s.opt.Now().Sub(s.loadedAt()) >= every && s.opt.Now().Sub(s.checked) >= every {
		s.checked = s.opt.Now()
		s.refresh()
	}
}

// after runs f on the window's thread in a while.
func (s *session) after(d time.Duration, f func()) {
	time.AfterFunc(d, func() {
		if s.ctx.Err() == nil {
			s.f.post(f)
		}
	})
}

// fetch loads a page. An answer to an older request, or for a page that was left, is dropped.
func fetch[T any](s *session, path string, set func(T)) {
	s.loadGen++
	gen, waiting := s.loadGen, true
	first := !s.page.loaded()
	if first {
		s.after(loadingAfter, func() {
			if waiting && gen == s.loadGen {
				s.loading = true
				s.f.render()
			}
		})
	}
	s.after(offlineAfter, func() {
		if waiting && gen == s.loadGen {
			s.noAnswer()
		}
	})
	go func() {
		v := new(T)
		sh, err := s.opt.Mac.Get(s.ctx, path, v)
		s.f.post(func() {
			waiting = false
			if gen != s.loadGen || s.ctx.Err() != nil {
				return
			}
			s.loading = false
			if err != nil {
				s.failed(err)
				return
			}
			s.answered(sh)
			if s.message == s.unread {
				s.message = nil
			}
			s.unread = nil
			s.times[keyOf(s.at)] = s.opt.Now()
			set(*v)
			s.f.render()
		})
	}()
}

func (s *session) answered(sh wire.Shell) {
	s.shell, s.known, s.silent, s.version = sh, true, time.Time{}, view.Up
}

func (s *session) noAnswer() {
	if s.silent.IsZero() {
		s.silent = s.opt.Now()
		s.opt.App.Unanswered()
		s.f.render()
	}
}

const strange = "The app and the Mac do not understand each other."

// failed handles a page that did not come.
func (s *session) failed(err error) {
	s.opt.Log.Warn("window: page not loaded", "page", s.at.Page, "error", err.Error())
	var no *pcapp.Refused
	switch {
	case errors.As(err, &no):
		s.answeredAnyway()
		switch no.Code {
		case wire.CodeNotFound:
			if s.at.ID != "" {
				s.message = &view.Message{Tone: wire.ToneWarning, Text: "This no longer exists."}
				s.gone()
				return
			}
			s.message = &view.Message{Tone: wire.ToneWarning, Text: "This page could not be loaded. Try again in a moment.", Details: no.Error(), Retry: &view.Act{Name: view.ActReload}}
		case wire.CodeBusy, wire.CodeUnavailable:
			s.message = &view.Message{Tone: wire.ToneWarning, Text: "The Mac is busy. Try again in a moment.", Retry: &view.Act{Name: view.ActReload}}
		default:
			s.message = &view.Message{Tone: wire.ToneCritical, Text: strange, Details: no.Error(), Retry: &view.Act{Name: view.ActReload}}
		}
		s.unread = s.message
		s.f.render()
	default:
		s.connection(err)
	}
}

// gone leaves a document or rule that does not exist any more for its list.
func (s *session) gone() {
	list := wire.Target{Page: wire.PageDashboard}
	switch s.at.Page {
	case wire.PageDocument:
		list.Page = wire.PageDocuments
		s.message.Text = "This document no longer exists."
	case wire.PageRule:
		list.Page = wire.PageRules
		s.message.Text = "This rule no longer exists."
	case wire.PageWaiting:
		s.message.Text = "This document no longer waits for you."
	}
	delete(s.pages, keyOf(s.at))
	s.show(list, false)
}

func (s *session) answeredAnyway() { s.silent, s.version = time.Time{}, view.Up }

// connection notes why nothing came back.
func (s *session) connection(err error) {
	switch {
	case errors.Is(err, pcapp.ErrMacOlder):
		s.version = view.MacOlder
	case errors.Is(err, pcapp.ErrMacNewer):
		s.version = view.MacNewer
	case errors.Is(err, pcapp.ErrTokenRejected):
		s.link = pcapp.Link{State: pcapp.LinkError, Cause: "The Mac does not know this PC any more. Run setup."}
	case errors.Is(err, pcapp.ErrTooLarge):
		s.message = &view.Message{Tone: wire.ToneCritical, Text: strange, Details: err.Error()}
	default:
		if l := s.opt.App.Link(); l.State != pcapp.LinkUp {
			s.link = l
			break
		}
		s.noAnswer()
	}
	s.f.render()
}

// action is something that changes the Mac.
type action struct {
	name string // for the button that shows it
	path string
	body any
	// done gets the result; refused the refusals the page handles itself (it returns false for others).
	done    func(wire.Done)
	refused func(*pcapp.Refused) bool
	// probe finds out what became of an action without an answer: whether it was carried out, and in
	// which words. It runs in another goroutine.
	probe func(ctx context.Context) (done bool, text string, err error)
	// kept is added to the message when the action was not done: what is on this PC all the same.
	kept string
}

// run sends an action, once (§18.3.4).
func (s *session) run(a action) {
	if s.running != "" || !s.online() {
		return
	}
	s.running, s.message = a.name, nil
	s.f.render()
	go func() {
		var d wire.Done
		sh, err := s.opt.Mac.Post(s.ctx, a.path, a.body, &d)
		s.f.post(func() { s.finished(a, d, sh, err) })
	}()
}

func (s *session) finished(a action, d wire.Done, sh wire.Shell, err error) {
	if s.ctx.Err() != nil {
		return
	}
	var no *pcapp.Refused
	switch {
	case err == nil:
		s.running = ""
		s.answered(sh)
		if d.Message != "" {
			s.message = &view.Message{Text: d.Message, Tone: d.Tone}
		}
		a.done(d)
	case errors.Is(err, pcapp.ErrLost):
		s.probe(a)
	case errors.As(err, &no):
		s.answeredAnyway()
		if no.Code == wire.CodePending {
			s.probe(a)
			break
		}
		s.running = ""
		if a.refused == nil || !a.refused(no) {
			s.refusal(no, a)
		}
	default:
		s.running = ""
		s.message = &view.Message{Tone: wire.ToneWarning, Text: "Nothing was changed. The Mac could not be reached." + a.kept}
		s.connection(err)
	}
	s.f.render()
}

func (s *session) refusal(no *pcapp.Refused, a action) {
	m := &view.Message{Tone: wire.ToneWarning, Text: no.Message}
	switch no.Code {
	case wire.CodeStopped:
		m.Tone, m.Text = wire.ToneCritical, "Nothing was changed. TidySafe is stopped on the Mac."
	case wire.CodeBusy, wire.CodeUnavailable:
		m.Text = "Nothing was changed. Try again in a moment."
	case wire.CodeConflict:
		if m.Text == "" {
			m.Text = "This has changed in the meantime. Check it again."
		}
		s.reload()
	case wire.CodeNotFound:
		m.Text = "This no longer exists."
		s.reload()
	case wire.CodeFields:
	default:
		m.Tone, m.Text, m.Details = wire.ToneCritical, strange, no.Error()
	}
	m.Text += a.kept
	s.message = m
	s.opt.Log.Warn("window: refused", "action", a.name, "status", no.Status, "code", no.Code)
}

// probe looks every 5 s, for at most 2 minutes, what became of an action whose answer is missing. The
// action is never sent again by itself.
func (s *session) probe(a action) {
	s.opt.Log.Warn("window: no answer to an action", "action", a.name)
	s.message = &view.Message{Tone: wire.ToneInfo, Text: "TidySafe is still working on it."}
	s.f.render()
	go func() {
		for tries := int(probeFor / probeEvery); tries > 0; tries-- {
			select {
			case <-s.ctx.Done():
				return
			case <-time.After(s.every):
			}
			if a.probe == nil {
				break
			}
			done, text, err := a.probe(s.ctx)
			if err != nil || !done {
				continue
			}
			s.f.post(func() {
				s.running = ""
				s.message = &view.Message{Text: text}
				a.done(wire.Done{Message: text})
				s.f.render()
			})
			return
		}
		s.f.post(func() {
			s.running = ""
			s.message = &view.Message{Tone: wire.ToneWarning, Text: "This was not done, as far as the Mac knows. Try again." + a.kept}
			s.reload()
			s.f.render()
		})
	}()
}

// act handles an action of the user.
func (s *session) act(a view.Act) {
	switch a.Name {
	case "":
	case view.ActGo:
		if a.To != nil {
			s.goTo(*a.To)
		}
	case view.ActCopy:
		s.f.copy(a.Arg)
	case view.ActReload:
		s.message = nil
		s.reload()
		s.f.render()
	case view.ActReconnect:
		s.opt.Reconnect()
	case view.ActSetup:
		s.opt.Maintain(RequestSetup)
	case view.ActMacUpdate:
		s.opt.Maintain(RequestMacUpdate)
	case view.ActEditRules:
		s.opt.Maintain(RequestEditRules)
	case view.ActEditSettings:
		s.opt.Maintain(RequestEditSettings)
	case view.ActRemove:
		s.opt.Maintain(RequestUninstall)
	case view.ActOpenFolder:
		s.openFolder(a.Root, a.Arg)
	case view.ActCloseBar:
		s.message = nil
		s.f.render()
	default:
		s.page.act(s, a)
	}
}

func (s *session) input(field, value string, done bool) { s.page.input(s, field, value, done) }

// lists is the state of the tables of a page.
type lists struct{ view.ListState }

func newLists() lists {
	return lists{view.ListState{Selected: map[string]string{}, Checked: map[string]bool{}}}
}

func (l lists) state(s *session) view.ListState {
	v := l.ListState
	v.Running = s.running
	return v
}

// Inputs of tables: "select:<table>" with a key, "check:<key>" with "1" or "".
const (
	inputSelect = "select:"
	inputCheck  = "check:"
	inputSort   = "sort:"
)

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
		q.Set(name, fmt.Sprint(n))
	}
}
