package ui

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"html/template"
	"log/slog"
	"math"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/secrets"
	"github.com/phsc84/tidysafe/internal/version"
)

// Backend is what the UI needs from the daemon. Pages never wait for the worker: their state
// comes from a snapshot and the data from the read-only index (§5.2).
type Backend interface {
	View() pipeline.View
	Read(func(*sql.DB) error) error
	// The document itself (§18.2). Preview may wait for the worker, which renders the pages.
	Text(fileID string) string
	Preview(ctx context.Context, fileID string, page int) ([]byte, error)
	OpenDocument(fileID string) (*os.File, string, error)
	// Commands run in the worker (§14.1).
	// FileItem files to the place the user saw, or nowhere (C137).
	FileItem(ctx context.Context, reviewID, action string, v *pipeline.ResolveValues, version int64, actorID string, wanted func(rel string) bool) (pipeline.ResolveResult, error)
	ResolveItem(ctx context.Context, reviewID, action string, v *pipeline.ResolveValues, version int64, actorID string) (pipeline.ResolveResult, error)
	CorrectFile(ctx context.Context, fileID string, version int64, actorID string) (pipeline.UndoResult, error)
	ConfirmFile(ctx context.Context, fileID string, version int64, v pipeline.ConfirmValues, actorID string) (pipeline.ConfirmResult, error)
	BulkApproveItems(ctx context.Context, ids []string, versions []int64, actorID string) (pipeline.BulkResult, error)
	DraftRule(ctx context.Context, reviewID string, in pipeline.RuleInput) (pipeline.RuleDraft, error)
	CreateRule(ctx context.Context, reviewID string, in pipeline.RuleInput, accept bool, actorID string) (pipeline.RuleDraft, error)
	MarkSeen(ctx context.Context, to int64, actorID string) error
	// AnchorAt reads the journal; 0 is its last record (§20.5).
	AnchorAt(seq int64) (number int64, hash, ts string, err error)
}

// Options configure the UI server.
type Options struct {
	Backend Backend
	Bind    string                        // ui.bind (S13)
	Secrets func() (*secrets.File, error) // reads secrets.yaml; called for every request with credentials
	Version string
	Policy  string // path of policy.yaml, shown on the Config page
	Clock   clock.Clock
	Logger  *slog.Logger
}

// Server serves the web UI.
type Server struct {
	b       Backend
	clk     clock.Clock
	log     *slog.Logger
	version string
	policy  string
	auth    *basicAuth
	key     []byte // CSRF tokens and flash cookies; random per process
	assets  map[string]asset
	pages   map[string]*template.Template
	mux     *http.ServeMux
	handler http.Handler

	urls      map[string]string // served names of the static files
	token     *basicAuth        // of /api (§18.3)
	anchors   *limiter
	summaries *limiter
	busy      chan struct{} // requests of /v1 that run now
}

// New builds the server; Serve runs it.
func New(o Options) (*Server, error) {
	g, err := NewGuard(o.Bind, staticPrefix)
	if err != nil {
		return nil, err
	}
	assets, urls, err := loadAssets()
	if err != nil {
		return nil, err
	}
	pages, err := loadTemplates(urls)
	if err != nil {
		return nil, err
	}
	s := &Server{b: o.Backend, clk: o.Clock, log: o.Logger, version: o.Version, policy: o.Policy, auth: newBasicAuth(o.Clock, o.Secrets),
		key: newKey(), assets: assets, pages: pages, mux: http.NewServeMux(), urls: urls, token: newTokenAuth(o.Clock, o.Secrets),
		anchors: &limiter{clk: o.Clock, per: time.Minute}, summaries: &limiter{clk: o.Clock, per: time.Hour},
		busy: make(chan struct{}, maxRequests)}
	s.handler = g.Wrap(s.mux)

	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	s.mux.HandleFunc("GET /static/{file}", s.static)
	s.get("/{$}", s.dashboard)
	s.post("/waiting/approve-selected", false, s.bulkApprove)
	s.get("/waiting/{id}", s.reviewItemPage)
	for _, a := range []string{pipeline.ActionApprove, pipeline.ActionFile, pipeline.ActionUnfile, pipeline.ActionReopen} {
		s.post("/waiting/{id}/"+a, false, s.resolve(a))
	}
	s.get("/waiting/{id}/rule", s.ruleDraftPage)
	s.post("/waiting/{id}/rule", false, s.createRule)
	s.get("/documents", s.documents)
	s.get("/documents.csv", s.documentsCSV)
	s.get("/log", s.logPage)
	s.get("/documents/{file_id}", s.filePage)
	s.post("/documents/{file_id}/correct", false, s.correct)
	s.post("/documents/{file_id}/confirm", false, s.confirm)
	s.get("/documents/{file_id}/preview/{page}", s.preview)
	s.get("/documents/{file_id}/download", s.download)
	s.get("/rules", s.rulesPage)
	s.get("/rules/{id}", s.rulePage)
	s.get("/settings", s.configPage)
	s.post("/seen", true, s.markSeen) // it moves no files
	s.mux.HandleFunc("GET /anchor", s.anchor)
	s.mux.HandleFunc("GET /api/summary", s.summary)
	s.mux.HandleFunc("GET /manifest.webmanifest", s.manifest)
	s.mux.Handle("/v1/", s.v1())
	s.mux.Handle("/", s.authed(func(w http.ResponseWriter, r *http.Request, user string) {
		s.message(w, r, user, http.StatusNotFound, "Page not found", "There is no page at this address.")
	}))
	return s, nil
}

// Handler returns the complete handler, request guard included.
func (s *Server) Handler() http.Handler { return s.handler }

// Serve answers requests on ln until ctx is cancelled; running requests get 5 s to finish.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{Handler: s.handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 90 * time.Second, // commands wait up to 60 s for the worker (§5.2)
		IdleTimeout:  2 * time.Minute, MaxHeaderBytes: 32 << 10, ErrorLog: slog.NewLogLogger(s.log.Handler(), slog.LevelWarn)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if srv.Shutdown(sctx) != nil {
			srv.Close()
		}
	}()
	err := srv.Serve(ln)
	if !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-done
	return nil
}

// userHandler is a handler behind Basic auth.
type userHandler func(w http.ResponseWriter, r *http.Request, user string)

func (s *Server) get(path string, h userHandler) { s.mux.Handle("GET "+path, s.authed(h)) }

// post registers a form action (§18.3, §18.4): Basic auth, same-origin, CSRF token, and 423
// while halted or under the kill switch, unless the action moves no files (whileLocked).
func (s *Server) post(path string, whileLocked bool, h userHandler) {
	s.mux.Handle("POST "+path, s.authed(func(w http.ResponseWriter, r *http.Request, user string) {
		if f := r.Header.Get("Sec-Fetch-Site"); f != "" && f != "same-origin" && f != "none" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
		if err := r.ParseForm(); err != nil {
			s.message(w, r, user, http.StatusBadRequest, "Form not accepted", "The form could not be read. Nothing was changed.")
			return
		}
		if !s.csrfOK(r, user) {
			s.message(w, r, user, http.StatusForbidden, "Form expired", "Nothing was changed. Go back, reload the page and try again.")
			return
		}
		if !whileLocked && locked(s.b.View()) {
			s.message(w, r, user, http.StatusLocked, "TidySafe is stopped", "Nothing was changed. Resume TidySafe on the Mac first.")
			return
		}
		h(w, r, user)
	}))
}

// authed asks for the UI password (§18.3).
func (s *Server) authed(h userHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pw, ok := r.BasicAuth(); ok {
			want := s.b.View().Policy.UI.Username
			good, err := s.auth.check(r.Context(), want, user, pw)
			if r.Context().Err() != nil {
				return // the browser gave up
			}
			if err != nil {
				s.log.Error("cannot read the UI password", "error", err.Error())
				http.Error(w, "the password cannot be checked; see the log on the Mac", http.StatusInternalServerError)
				return
			}
			if good {
				h(w, r, want)
				return
			}
			s.log.Warn("UI login refused")
		}
		w.Header().Set("WWW-Authenticate", authRealm)
		http.Error(w, "login required", http.StatusUnauthorized)
	})
}

// locked: no action that moves files is possible (§18.4).
func locked(v pipeline.View) bool { return v.Halted != nil || v.KillSwitch }

// navItem is one entry of the sidebar (§18.5, §18.7); Key is its Alt shortcut.
type navItem struct {
	Name, Path, Glyph, Key string
	Count, New             int // on the Dashboard: waiting for you, new since the last visit (C103)
	Current                bool
}

// navItems is the menu of C103: Dashboard, Documents, Rules, Settings, Log.
var navItems = []navItem{
	{Name: "Dashboard", Path: "/", Glyph: "", Key: "1"},
	{Name: "Documents", Path: "/documents", Glyph: "\ue8a5", Key: "2"},
	{Name: "Rules", Path: "/rules", Glyph: "", Key: "3"},
	{Name: "Settings", Path: "/settings", Glyph: "", Key: "4"},
	{Name: "Log", Path: "/log", Glyph: "\ue81c", Key: "5"},
}

// page is the data of the shell; Body belongs to the page's own template.
type page struct {
	Title, Desc string
	Crumb       string   // last part of the breadcrumb
	Parent      *navItem // the list a detail page belongs to; nil: TidySafe
	Nav         []navItem
	Refresh     int    // seconds, 0 = none
	Stopped     string // banner of §18.4, "" while running
	StoppedWhy  string // the reason in words (C130), with StoppedCode, the word of halt.json, as its tooltip
	StoppedCode string
	Flash       *flash
	Mode        string // badge text
	ModeText    string // what the mode means
	ModeClass   string
	User        string
	Version     string // as a date (C134)
	Build       string // its commit
	Body        any
}

var modeBadges = map[string][3]string{
	config.ModeDryRun:     {"DRY RUN", "dry-run", "TidySafe only shows what it would do. Nothing is moved or renamed."},
	config.ModeSupervised: {"SUPERVISED", "supervised", "Nothing is filed without your approval."},
	config.ModeLive:       {"LIVE", "live", "Clear documents are filed without asking, the others wait for you."},
}

// haltTexts are the reasons of §12.6 in words (C130), and what comes before "tidysafe resume".
var haltTexts = map[string]string{
	pipeline.HaltCircuitBreaker:   "Several documents in a row could not be processed.",
	pipeline.HaltJournalFailure:   "The journal could not be written. Restart TidySafe on the Mac first.",
	pipeline.HaltIndexFailure:     "The index does not match the journal. Run tidysafe reindex on the Mac first.",
	pipeline.HaltChainMismatch:    "The journal and the index do not match. Look into this before you go on.",
	pipeline.HaltRecoveryConflict: "It is not clear how an interrupted move of a file ended. Look into this before you go on.",
	pipeline.HaltRecoveryMissing:  "The file of an interrupted move was not found. Look into this before you go on.",
	pipeline.HaltConfigTamper:     "The settings were changed in an unexpected way. Look into this before you go on.",
}

func haltText(reason string) string {
	if t := haltTexts[reason]; t != "" {
		return t
	}
	return "The reason is not known; see the log on the Mac."
}

// render fills the shell and writes the page. path is the nav entry to mark as current.
func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, tpl, path, user string, p page) {
	v := s.b.View()
	p.User, p.Version, p.Build = user, version.Short(s.version, v.Policy.Location), version.Commit(s.version)
	if f := s.takeFlash(w, r); p.Flash == nil { // the message of this very request goes first
		p.Flash = f
	}
	badge := modeBadges[v.Policy.Runtime.Mode]
	p.Mode, p.ModeClass, p.ModeText = badge[0], badge[1], badge[2]
	p.Stopped, p.StoppedWhy, p.StoppedCode = stopped(v)
	review, unseen := s.counts(v)
	for _, n := range navItems {
		n.Current = n.Path == path
		if n.Path == "/" {
			n.Count, n.New = review, unseen
		}
		p.Nav = append(p.Nav, n)
	}
	var buf bytes.Buffer
	if err := s.pages[tpl].Execute(&buf, p); err != nil {
		s.log.Error("page not rendered", "page", tpl, "error", err.Error())
		http.Error(w, "the page could not be built; see the log on the Mac", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	w.Write(buf.Bytes())
}

// stopped says that TidySafe is stopped and why (§18.4); "" while it runs.
func stopped(v pipeline.View) (text, why, code string) {
	switch {
	case v.Halted != nil:
		return "Halted since " + localTime(v.Halted.Since, v.Policy.Location) + ".", haltText(v.Halted.Reason), v.Halted.Reason
	case v.KillSwitch:
		return "The kill switch is on.", "", ""
	}
	return "", "", ""
}

// counts are the two numbers at the Dashboard: waiting for the user, new since the last visit (C103).
func (s *Server) counts(v pipeline.View) (review, unseen int) {
	s.b.Read(func(db *sql.DB) error { // without an index the counts stay 0
		review = count(db, openReview, v.Policy.Runtime.Mode == config.ModeDryRun)
		unseen = count(db, `SELECT COUNT(DISTINCT e.file_id) FROM events e WHERE `+sinceActivity+` AND e.file_id IS NOT NULL`, pipeline.SeenSeq(db), int64(math.MaxInt64), false)
		return nil
	})
	return review, unseen
}

// unavailable answers a page whose data cannot be read, e.g. during a reindex.
func (s *Server) unavailable(w http.ResponseWriter, r *http.Request, user, title string, err error) {
	s.log.Warn("page not available", "page", title, "error", err.Error())
	s.message(w, r, user, http.StatusServiceUnavailable, title, "The index is not available right now. Reload the page in a moment.")
}

// message shows a page that only says something.
func (s *Server) message(w http.ResponseWriter, r *http.Request, user string, status int, title, text string) {
	s.render(w, r, status, "message", r.URL.Path, user, page{Title: title, Crumb: title, Desc: text})
}

func count(db *sql.DB, q string, args ...any) int {
	var n int
	db.QueryRow(q, args...).Scan(&n)
	return n
}

// openReview counts what Waiting for you lists; its argument is true in dry run.
const openReview = `SELECT COUNT(*) FROM review_items r JOIN files f ON f.file_id = r.file_id WHERE r.status = 'open' AND ` + listedItem
