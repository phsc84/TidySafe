package pcgui

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/pcapp"
	"github.com/phsc84/tidysafe/internal/wire"
	"github.com/phsc84/tidysafe/internal/wire/testdata"
)

// fakeMac answers with the examples both programs share (internal/wire/testdata).
type fakeMac struct {
	mu     sync.Mutex
	answer map[string]string // address without the query → example
	fail   map[string]error  // "GET /v1/…", or "" for everything
	calls  []string
	bodies []string
	hold   chan struct{} // answers wait for it
	posted string        // example or JSON of the next action's page
}

func newFakeMac() *fakeMac {
	return &fakeMac{answer: map[string]string{"/v1/dashboard": "dashboard", "/v1/documents": "documents", "/v1/bin": "bin", "/v1/rules": "rules", "/v1/settings": "settings",
		"/v1/log": "log", "/v1/log/technical": "technical"}, fail: map[string]error{}}
}

func (m *fakeMac) set(f func()) { m.mu.Lock(); f(); m.mu.Unlock() }

func (m *fakeMac) called() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.calls)
}

// sent returns the bodies of the calls, in the order of called.
func (m *fakeMac) sent() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.bodies)
}

func example(name string) ([]byte, error) { return testdata.Files.ReadFile(name + ".json") }

func (m *fakeMac) do(ctx context.Context, method, path string, body, v any) (wire.Shell, error) {
	m.mu.Lock()
	call := method + " " + path
	m.calls = append(m.calls, call)
	b, _ := json.Marshal(body)
	m.bodies = append(m.bodies, string(b))
	addr, _, _ := strings.Cut(path, "?")
	err := m.fail[method+" "+addr]
	if e := m.fail[""]; e != nil {
		err = e
	}
	name, hold := m.answer[addr], m.hold
	if method == "POST" && !strings.HasSuffix(addr, "/preview") && !strings.HasSuffix(addr, "/check") {
		name = m.posted
	}
	m.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return wire.Shell{}, ctx.Err()
		}
	}
	if err != nil {
		return wire.Shell{}, err
	}
	raw := []byte(name)
	if !strings.HasPrefix(name, "{") {
		if raw, err = example(name); err != nil {
			return wire.Shell{}, &pcapp.Refused{Status: 404, Code: wire.CodeNotFound, Message: "?"}
		}
	}
	var env wire.Envelope[json.RawMessage]
	if err := json.Unmarshal(raw, &env); err != nil {
		return wire.Shell{}, err
	}
	if err := json.Unmarshal(env.Page, v); err != nil {
		return wire.Shell{}, err
	}
	pcapp.Clean(v)
	return env.Shell, nil
}

func (m *fakeMac) Get(ctx context.Context, path string, v any) (wire.Shell, error) {
	return m.do(ctx, "GET", path, nil, v)
}
func (m *fakeMac) Post(ctx context.Context, path string, body, v any) (wire.Shell, error) {
	return m.do(ctx, "POST", path, body, v)
}
func (m *fakeMac) Image(_ context.Context, path string) (image.Image, error) {
	m.set(func() { m.calls = append(m.calls, "IMG "+path) })
	img := image.NewRGBA(image.Rect(0, 0, 300, 420))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	for y := 40; y < 380; y += 12 {
		for x := 30; x < 270-y%50; x++ {
			img.Set(x, y, color.Gray{90})
		}
	}
	return img, nil
}
func (m *fakeMac) Download(_ context.Context, path string, w io.Writer) (time.Time, error) {
	m.set(func() { m.calls = append(m.calls, "FILE "+path) })
	_, err := io.WriteString(w, "content")
	return time.Date(2024, 3, 5, 9, 30, 0, 0, time.UTC), err
}

// fakeApp is the resident app.
type fakeApp struct {
	mu       sync.Mutex
	link     pcapp.Link
	watch    func()
	place    *pcapp.WindowPlace
	columns  map[string][]int
	asked    int
	maintain []Request
	settings pcapp.Config
	saveErr  error // of the settings
}

func newFakeApp() *fakeApp {
	return &fakeApp{link: pcapp.Link{State: pcapp.LinkUp, Tail: 42}, columns: map[string][]int{}, settings: pcapp.DefaultConfig()}
}

func (a *fakeApp) Link() pcapp.Link             { a.mu.Lock(); defer a.mu.Unlock(); return a.link }
func (a *fakeApp) Watch(f func())               { a.mu.Lock(); a.watch = f; a.mu.Unlock() }
func (a *fakeApp) Unanswered()                  { a.mu.Lock(); a.asked++; a.mu.Unlock() }
func (a *fakeApp) Place() *pcapp.WindowPlace    { return a.place }
func (a *fakeApp) SetPlace(p pcapp.WindowPlace) { a.place = &p }
func (a *fakeApp) Columns(t string, n int) []int {
	if w := a.columns[t]; len(w) == n {
		return w
	}
	return nil
}
func (a *fakeApp) SetColumns(t string, w []int) { a.columns[t] = w }
func (a *fakeApp) Settings() pcapp.Config       { return a.settings }

// save changes the settings unless they were refused; other errors come from writing the file.
func (a *fakeApp) save(f func(*pcapp.Config)) error {
	var bad *pcapp.ConfigError
	if !errors.Is(a.saveErr, pcapp.ErrPath) && !errors.Is(a.saveErr, pcapp.ErrNotRead) && !errors.As(a.saveErr, &bad) {
		f(&a.settings)
	}
	return a.saveErr
}

func (a *fakeApp) SetArchiveFolder(r string) error {
	return a.save(func(c *pcapp.Config) { c.ArchiveFolder = r })
}
func (a *fakeApp) SetMoveBackFolder(p string) error {
	return a.save(func(c *pcapp.Config) { c.MoveBackFolder = p })
}
func (a *fakeApp) SetShowNotifications(on bool) error {
	return a.save(func(c *pcapp.Config) { c.ShowNotifications = on })
}
func (a *fakeApp) SetOpenAtLogon(on bool) error {
	return a.save(func(c *pcapp.Config) { c.OpenAtLogon = on })
}
func (a *fakeApp) SetInterval(i pcapp.Interval, n int) error {
	return a.save(func(c *pcapp.Config) {
		*[]*int{&c.PollIntervalSeconds, &c.NotifyMinIntervalSeconds, &c.OfflineNotifyAfterSeconds}[i] = n
	})
}

func (a *fakeApp) set(l pcapp.Link) {
	a.mu.Lock()
	a.link = l
	f := a.watch
	a.mu.Unlock()
	if f != nil {
		f()
	}
}

var testNow = time.Date(2026, 12, 7, 12, 0, 0, 0, time.Local)

func testOptions(m *fakeMac, a *fakeApp) Options {
	return Options{App: a, Mac: m, Reconnect: func() {}, Maintain: func(r Request) { a.maintain = append(a.maintain, r) }, Now: func() time.Time { return testNow },
		ConfigPath: `C:\Users\muster\AppData\Local\TidySafe\config.json`}
}

// fakeFront runs the session without a window: the test handles what is posted.
type fakeFront struct {
	mu      sync.Mutex // of opened and fail
	fail    error
	posted  chan func()
	copied  string
	yes     bool
	saved   string
	down    string // Downloads
	picked  string // of pickFolder, "" = cancelled
	start   string // where it began
	opened  []string
	asked   []string
	focused string
}

func newFakeFront() *fakeFront { return &fakeFront{posted: make(chan func(), 1000), yes: true} }

func (f *fakeFront) post(g func())   { f.posted <- g }
func (f *fakeFront) render()         {}
func (f *fakeFront) copy(s string)   { f.copied = s }
func (f *fakeFront) focus(id string) { f.focused = id }
func (f *fakeFront) ask(title, text, yes string) bool {
	f.asked = append(f.asked, title+" "+text)
	return f.yes
}
func (f *fakeFront) saveAs(name string) (string, bool) { return f.saved, f.saved != "" }
func (f *fakeFront) pickFolder(_, start string) (string, bool) {
	f.start = start
	return f.picked, f.picked != ""
}
func (f *fakeFront) downloads() (string, error) { return f.down, nil }
func (f *fakeFront) openFolder(p string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opened = append(f.opened, p)
	return f.fail
}
func (f *fakeFront) shown() []string    { f.mu.Lock(); defer f.mu.Unlock(); return slices.Clone(f.opened) }
func (f *fakeFront) failOpen(err error) { f.mu.Lock(); f.fail = err; f.mu.Unlock() }

// until handles posted functions until ok.
func (f *fakeFront) until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for !ok() {
		select {
		case g := <-f.posted:
			g()
		case <-deadline:
			t.Fatal("not reached: " + what)
		}
	}
}

func refusedWith(code, message string) error {
	return &pcapp.Refused{Status: 409, Code: code, Message: message}
}

func newTestSession(t *testing.T) (*session, *fakeMac, *fakeApp, *fakeFront) {
	t.Helper()
	m, a, f := newFakeMac(), newFakeApp(), newFakeFront()
	s := newSession(testOptions(m, a), f)
	s.every = 5 * time.Millisecond
	t.Cleanup(s.close)
	return s, m, a, f
}
