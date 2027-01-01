// Package api is the interface of the daemon for the window of the PC app (SPEC-gui §18.3): JSON
// over the SSH tunnel, never a page for a browser. The Mac decides, the PC draws (D36).
package api

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"math"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/secrets"
)

// Backend is what the interface needs from the daemon. Pages never wait for the worker: their state
// comes from a snapshot and the data from the read-only index (§5.2).
type Backend interface {
	View() pipeline.View
	Read(func(*sql.DB) error) error
	// The document itself. Preview and Words may wait for the worker, which renders and reads the pages.
	Text(fileID string) string
	Preview(ctx context.Context, fileID string, page int) ([]byte, error)
	Words(ctx context.Context, fileID string) ([][]extract.Word, error) // on the pages of Preview
	OpenDocument(fileID string) (*os.File, string, error)
	// Commands run in the worker (§14.1).
	// FileItem files to the place the user saw, or nowhere (C137).
	FileItem(ctx context.Context, reviewID, action string, v *pipeline.ResolveValues, version int64, actorID string, wanted func(rel string) bool) (pipeline.ResolveResult, error)
	ResolveItem(ctx context.Context, reviewID, action string, v *pipeline.ResolveValues, version int64, actorID string) (pipeline.ResolveResult, error)
	// TrashItem puts a waiting document into the trash; back: the PC has it in Downloads (C143).
	TrashItem(ctx context.Context, reviewID string, back bool, version int64, actorID string) error
	RestoreFile(ctx context.Context, fileID string, version int64, actorID string) (pipeline.UndoResult, error)
	EmptyTrash(ctx context.Context, upTo int64, actorID string) (pipeline.EmptyResult, error)
	CorrectFile(ctx context.Context, fileID string, version int64, actorID string) (pipeline.UndoResult, error)
	ConfirmFile(ctx context.Context, fileID string, version int64, v pipeline.ConfirmValues, actorID string) (pipeline.ConfirmResult, error)
	BulkApproveItems(ctx context.Context, items []pipeline.BulkItem, actorID string) (pipeline.BulkResult, error)
	DraftRule(ctx context.Context, reviewID string, in pipeline.RuleInput) (pipeline.RuleDraft, error)
	CreateRule(ctx context.Context, reviewID string, in pipeline.RuleInput, accept bool, actorID string) (pipeline.RuleDraft, error)
	MarkSeen(ctx context.Context, to int64, actorID string) error
	MarkLogSeen(ctx context.Context, to int64, actorID string) error
	// LookForUploads asks the ingest agent for a look now; false: uploads are switched off (C236).
	LookForUploads() bool
	// AnchorAt reads the journal; 0 is its last record (§20.5).
	AnchorAt(seq int64) (number int64, hash, ts string, err error)
}

// Options configure the server.
type Options struct {
	Backend Backend
	Bind    string                        // ui.bind (S13)
	Secrets func() (*secrets.File, error) // reads secrets.yaml; called for every request, so that a removed token stops working at once
	Version string
	Policy  string // path of policy.yaml, shown on the Settings page
	Clock   clock.Clock
	Logger  *slog.Logger
}

// Server answers the PC app.
type Server struct {
	b       Backend
	clk     clock.Clock
	log     *slog.Logger
	version string
	policy  string
	tokens  *tokenAuth
	busy    *slots
	handler http.Handler
}

// New builds the server; Serve runs it.
func New(o Options) (*Server, error) {
	host, err := CheckBind(o.Bind)
	if err != nil {
		return nil, err
	}
	s := &Server{b: o.Backend, clk: o.Clock, log: o.Logger, version: o.Version, policy: o.Policy, tokens: newTokenAuth(o.Clock, o.Secrets), busy: newSlots()}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) }) // no token, no data
	mux.Handle("/", s.v1())
	s.handler = guard(host, mux)
	return s, nil
}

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

// locked: no action that moves files is possible (§18.4).
func locked(v pipeline.View) bool { return v.Halted != nil || v.KillSwitch }

// modeTexts say what a mode means.
var modeTexts = map[string]string{
	config.ModeDryRun:     "TidySafe only shows what it would do. Nothing is moved or renamed.",
	config.ModeSupervised: "Nothing is filed without your approval.",
	config.ModeLive:       "Clear documents are filed without asking, the others wait for you.",
}

// haltTexts are the reasons of §12.6 in words (C130), and what comes before "tidysafe resume".
var haltTexts = map[string]string{
	pipeline.HaltCircuitBreaker:   "Several documents in a row could not be processed.",
	pipeline.HaltJournalFailure:   "The journal could not be written. Restart TidySafe on the Mac first.",
	pipeline.HaltIndexFailure:     "The index does not match the journal. Run tidysafe reindex on the Mac first.",
	pipeline.HaltChainMismatch:    "The journal and the index do not match. Look into this before you go on.",
	pipeline.HaltRecoveryConflict: "It is not clear how an interrupted move of a file ended. Look into this before you go on.",
	pipeline.HaltRecoveryMissing:  "The file of an interrupted move was not found. Look into this before you go on.",
	pipeline.HaltRecoveryFailed:   "The interrupted moves could not be checked. Look into this before you go on.",
	pipeline.HaltMoveUnfinished:   "Moving a file was interrupted. Going on checks first where the file is.",
	pipeline.HaltInternalError:    "An unexpected error in TidySafe; the log on the Mac says where.",
	pipeline.HaltConfigTamper:     "The settings were changed in an unexpected way. Look into this before you go on.",
}

func haltText(reason string) string {
	if t := haltTexts[reason]; t != "" {
		return t
	}
	return "The reason is not known; see the log on the Mac."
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
func (s *Server) counts(v pipeline.View) (review, unseen int, err error) {
	err = s.b.Read(func(db *sql.DB) error {
		seen, err := pipeline.SeenSeq(db)
		if err != nil {
			return err
		}
		if review, err = count(db, openReview, v.Policy.Runtime.Mode == config.ModeDryRun); err != nil {
			return err
		}
		unseen, err = count(db, `SELECT COUNT(DISTINCT e.file_id) FROM events e WHERE `+sinceActivity, seen, int64(math.MaxInt64), false)
		return err
	})
	if errors.Is(err, pipeline.ErrNoIndex) {
		err = nil // without an index the counts stay 0; the page says so
	}
	return review, unseen, err
}

func count(db *sql.DB, q string, args ...any) (n int, err error) {
	err = db.QueryRow(q, args...).Scan(&n)
	return n, err
}

// openReview counts what Waiting for you lists; its argument is true in dry run.
const openReview = `SELECT COUNT(*) FROM review_items r JOIN files f ON f.file_id = r.file_id WHERE r.status = 'open' AND ` + listedItem
