package pipeline

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/llm"
	"github.com/phsc84/tidysafe/internal/naming"
	"github.com/phsc84/tidysafe/internal/rules"
	"github.com/phsc84/tidysafe/internal/scan"
)

// backoff before retrying a file after an unexpected error (§12.6).
var backoff = []time.Duration{time.Second, 5 * time.Second, 30 * time.Second}

// runner holds the worker-owned state of the run loop.
type runner struct {
	tracker      *scan.Tracker
	skips        *scan.SkipLog
	deferred     map[string]bool // name + reason already logged (file_deferred once, §15.5)
	waiting      map[string]bool // names deferred in the last scan (dashboard)
	failures     map[string]*failure
	extractor    *extract.Extractor
	exec         *executor.Executor
	rules        *rules.Compiled
	senderKey    []byte
	texts        archiveTexts
	model        modelState
	checked      map[string]string    // dry run: file_id → state for which its decision was confirmed (sameAsBefore)
	asOf         *dates.Date          // self-test (C127): decide as on this day, knowing only older documents
	noPreview    map[string]bool      // documents the tools cannot render (§18.6.3)
	keepTrash    map[string]bool      // files in the trash that are not the document any more (§12.8)
	cacheChecked time.Time            // last look for texts without a document (§12.7)
	waitSince    map[string]time.Time // inbox name → deferred since
	sync         syncState
	n            int // per-file tmp dir counter
}

type failure struct {
	attempts  int
	next      time.Time
	fileID    string // known once the file was hashed for the step to review
	escalated bool   // the one to_review (action_failed) has been done
	intentSeq int64  // its intent, referenced by the blocked result
	blocked   bool
}

// RunCounts are the counts of run_finished (§15.5).
type RunCounts struct {
	Filed     int `json:"filed"`
	Review    int `json:"review"`
	Duplicate int `json:"duplicate"`
	Deferred  int `json:"deferred"`
	Skipped   int `json:"skipped"`
	Errors    int `json:"errors"`
}

// RunResult answers run_once (§17.1).
type RunResult struct {
	RunID  string    `json:"run_id"`
	Counts RunCounts `json:"counts"`
}

// initRun sets up the run loop at start: rules, extractor, executor, rate limit, recovery.
func (d *Daemon) initRun() error {
	p := d.cfg.Policy
	var err error
	self := d.opts.Self
	if self == "" {
		if self, err = os.Executable(); err != nil {
			return fmt.Errorf("pipeline: %w", err)
		}
		if real, err := filepath.EvalSymlinks(self); err == nil {
			self = real
		}
	}
	x := &extract.Extractor{
		Runner: &extract.Runner{Self: self, Timeout: p.Extraction.Timeout.D(), CPUSeconds: int(p.Extraction.Timeout.D().Seconds()),
			FileSizeBytes: extract.ToolFileSize},
		Opts: ExtractOptions(p),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	x.Versions = x.DetectVersions(ctx, filepath.Join(d.stateDir, "tmp"))
	cancel()
	roots := map[string]string{executor.RootInbox: p.Paths.Inbox, executor.RootReview: p.Paths.Review,
		executor.RootDuplicates: p.Paths.Duplicates, executor.RootArchive: p.Paths.ArchiveRoot, executor.RootTrash: trashDir(p)}
	ex := executor.New(roots, p.Paths.ArchiveRootID, uint64(p.Runtime.MinFreeDiskMB), p.Runtime.MaxMovesPerHour,
		d.appendForExecutor, d.gate, d.clk)
	ex.InArchive = p.Paths.InArchive // paths change only with a restart (§7.4)
	if d.opts.CheckVolume != nil {   // tests
		ex.CheckVolume = d.opts.CheckVolume
	}
	d.run = &runner{tracker: scan.NewTracker(p.Runtime.StableAfter.D()), skips: scan.NewSkipLog(),
		deferred: map[string]bool{}, waiting: map[string]bool{}, failures: map[string]*failure{}, extractor: x, exec: ex, senderKey: d.senderKey,
		noPreview: map[string]bool{}, keepTrash: map[string]bool{}, texts: newArchiveTexts(), model: newModelState(), checked: map[string]string{},
		waitSince: map[string]time.Time{},
		sync:      syncState{hashes: map[string]hashedFile{}, tried: map[string]bool{}}}
	if err := d.loadRules(); err != nil {
		return err
	}
	return nil
}

// ExtractOptions are the settings for reading documents (§9).
func ExtractOptions(p *config.Policy) extract.Options {
	t := p.Paths.Tools
	return extract.Options{
		Tools:      extract.Tools{Pdfinfo: t.Pdfinfo, Pdftotext: t.Pdftotext, Pdftoppm: t.Pdftoppm, Tesseract: t.Tesseract, Sips: t.Sips},
		OCREnabled: p.Extraction.OCR.Enabled, Languages: p.Extraction.OCR.Languages, MaxPages: p.Extraction.OCR.MaxPages,
		DPI: p.Extraction.OCR.DPI, PDFTextMinChars: p.Extraction.PDFTextMinChars, TextHeadChars: p.Extraction.TextHeadChars,
	}
}

// loadRules parses rules_repo/rules.yaml (S12 has validated it at start) and records its hash.
func (d *Daemon) loadRules() error {
	path := filepath.Join(d.cfg.Policy.Paths.RulesRepo, RulesFile)
	d.rulesStamp = statStamp(path) // also if it is refused: config_rejected once per change (§7.4)
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("pipeline: rules: %w", err)
	}
	cats := map[string]bool{}
	for id := range d.cfg.Policy.Categories {
		cats[id] = true
	}
	c, err := rules.Parse(b, cats)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	d.run.rules, d.rulesSHA256 = c, hex.EncodeToString(sum[:])
	return nil
}

// gate is the executor's step-1 check: halted or kill switch (§12.3).
func (d *Daemon) gate() string {
	switch {
	case d.halted != nil:
		return executor.ReasonHalted
	case killSwitchPresent(d.cfg.Policy.Runtime.KillSwitchFile):
		return executor.ReasonKillSwitch
	}
	return ""
}

func (d *Daemon) appendForExecutor(ev journal.Event) (journal.Record, error) {
	if ev.Actor == journal.ActorDaemon {
		ev.RunID = d.currentRun
	}
	return d.appendAs(ev)
}

// recentMoves seeds the rate limiter: ok results of rate-limited ops within the last hour (§12.4).
func (d *Daemon) recentMoves() ([]time.Time, error) {
	since := d.clk.Now().Add(-time.Hour).UTC().Format(journal.TimeLayout)
	var out []time.Time
	err := d.rows(`SELECT ts FROM events WHERE event = 'action_result' AND ts >= ?
		AND json_extract(data, '$.status') = 'ok' AND json_extract(data, '$.op') IN ('file', 'to_review', 'to_duplicates')`, []any{since}, func(scan func(...any) error) error {
		var ts string
		if err := scan(&ts); err != nil {
			return err
		}
		t, err := time.Parse(journal.TimeLayout, ts)
		out = append(out, t)
		return err
	})
	return out, err
}

// startRecovery seeds the rate limiter and runs crash recovery after config_loaded (§8.1).
func (d *Daemon) startRecovery() {
	if d.indexBroken || d.journalBroken {
		return // halted already; recovery runs after reindex and restart
	}
	moves, err := d.recentMoves()
	if err != nil {
		return // halted
	}
	d.run.exec.Rate.Seed(moves)
	d.recover()
}

// unfinishedMoves are the intents without a result (§12.5).
func (d *Daemon) unfinishedMoves() ([]executor.Intent, error) {
	var recs []journal.Record
	err := d.rows(`SELECT seq, actor, COALESCE(actor_id, ''), COALESCE(file_id, ''), data FROM events
		WHERE event = 'action_intent' AND seq NOT IN (SELECT CAST(json_extract(data, '$.intent_seq') AS INTEGER) FROM events
			WHERE event = 'action_result' AND json_extract(data, '$.intent_seq') IS NOT NULL) ORDER BY seq`, nil, func(scan func(...any) error) error {
		r := journal.Record{Event: "action_intent", FileID: new(string), ActorID: new(string)}
		var data string
		if err := scan(&r.Seq, &r.Actor, r.ActorID, r.FileID, &data); err != nil {
			return err
		}
		dec := json.NewDecoder(strings.NewReader(data))
		dec.UseNumber()
		recs = append(recs, r)
		return dec.Decode(&recs[len(recs)-1].Data)
	})
	if err != nil {
		return nil, err
	}
	return executor.PendingIntents(recs)
}

// recover runs §12.5 for every intent without a result (read from the index). If it cannot tell what
// became of one, the daemon halts: nothing moves while a move is unfinished (I7).
func (d *Daemon) recover() {
	pending, err := d.unfinishedMoves()
	if err != nil {
		d.halt(HaltRecoveryFailed, errorCode(err))
		return
	}
	if len(pending) == 0 {
		return
	}
	if err := d.run.exec.CheckVolume(); err != nil { // without the disk every file is missing
		d.halt(HaltRecoveryFailed, "archive_unavailable")
		return
	}
	results, err := d.run.exec.Recover(pending)
	for _, r := range results {
		d.log.Info("recovered intent", "intent_seq", r.Intent.Seq, "status", r.Status)
	}
	switch {
	case err == nil:
	case !errors.Is(err, executor.ErrRecoveryHalt):
		d.halt(HaltRecoveryFailed, errorCode(err))
	case strings.Contains(err.Error(), executor.StatusRecoveredConflict):
		d.halt(HaltRecoveryConflict, err.Error())
	default:
		d.halt(HaltRecoveryMissing, err.Error())
	}
}

// runScan is one pass over the inbox (§8.1). Runs that do nothing write no events: run_started
// is appended before the first event of a run, run_finished only if a run started.
func (d *Daemon) runScan(trigger string, forceDryRun bool) RunResult {
	var res RunResult
	if d.halted != nil || d.journalBroken || d.indexBroken {
		return res
	}
	d.checkKillSwitch()
	if d.killSwitch {
		return res
	}
	if st := statStamp(filepath.Join(d.cfg.Policy.Paths.RulesRepo, RulesFile)); st != d.rulesStamp {
		if err := d.loadRules(); err != nil {
			d.appendEvent("config_rejected", "", map[string]any{"file": RulesFile, "error": err.Error()})
		} else {
			d.logConfigLoaded("rules_change")
		}
	}
	p := d.cfg.Policy
	start := d.clk.Now()
	runID := ulid.MustNew(ulid.Timestamp(start), rand.Reader).String()
	d.pendingRun, d.pendingTrigger, d.currentRun = runID, trigger, ""
	defer func() { d.pendingRun, d.currentRun = "", "" }()

	listing, err := scan.List(p.Paths.Inbox, p.IgnoreRE)
	if err != nil {
		d.log.Error("inbox scan failed", "error", err.Error())
		return res
	}
	d.run.waiting = map[string]bool{}
	defer d.keepWaiting()
	for _, s := range d.run.skips.New(listing.Skips) {
		d.runEvent("file_skipped", "", map[string]any{"original_name": s.Name, "reason": s.Reason})
		res.Counts.Skipped++
	}
	d.closeVanished()
	d.run.tracker.Retain(listing.Files)
	processed := 0
	for _, e := range listing.Files {
		d.runQuick()
		if processed >= p.Runtime.MaxFilesPerRun || d.halted != nil || d.ctx.Err() != nil {
			break
		}
		if processed > 0 && len(d.queue) > 0 { // the user does not wait for a whole inbox (§5.2)
			select {
			case d.again <- struct{}{}:
			default:
			}
			break
		}
		d.checkKillSwitch()
		if d.killSwitch {
			break
		}
		outcome := d.processFile(e, forceDryRun)
		switch outcome {
		case decide.File:
			res.Counts.Filed++
		case decide.Review:
			res.Counts.Review++
		case decide.Duplicate:
			res.Counts.Duplicate++
		case decide.Defer:
			res.Counts.Deferred++
		case "error":
			res.Counts.Errors++
		case "":
			continue // silent (memoized, blocked, waiting for a retry)
		default:
			res.Counts.Skipped++
		}
		processed++
	}
	if d.currentRun != "" {
		d.runEvent("run_finished", "", map[string]any{"duration_ms": d.clk.Now().Sub(start).Milliseconds(), "counts": res.Counts})
		res.RunID = d.currentRun
	}
	return res
}

// runEvent appends a daemon event of the current run, starting the run first if needed.
func (d *Daemon) runEvent(event, fileID string, data map[string]any) (journal.Record, error) {
	if d.currentRun == "" && d.pendingRun != "" {
		d.currentRun = d.pendingRun
		if _, err := d.appendAs(journal.Event{Event: "run_started", Actor: journal.ActorDaemon, RunID: d.currentRun,
			Data: map[string]any{"trigger": d.pendingTrigger}}); err != nil {
			return journal.Record{}, err
		}
	}
	return d.appendAs(journal.Event{Event: event, Actor: journal.ActorDaemon, RunID: d.currentRun, FileID: fileID, Data: data})
}

// errPanic: reading or deciding a document ended in a panic.
var errPanic = errors.New("pipeline: panic")

// processFile is the per-file flow of §8.3. It returns the decision kind, "error" or "" (silent). A
// panic is an error of this document, which is blocked in the end like after any other (§12.6).
func (d *Daemon) processFile(e scan.Entry, forceDryRun bool) (outcome string) {
	defer func() {
		if r := recover(); r != nil {
			d.panicked("document", r)
			outcome = d.fileError(e, errPanic)
		}
	}()
	p := d.cfg.Policy
	now := d.clk.Now()
	if f := d.run.failures[e.Name]; f != nil && (f.blocked || now.Before(f.next)) {
		return "" // waiting for the next retry, or blocked until `tidysafe retry` (§12.6)
	}
	if d.blockedInInbox(e.Name) {
		return "" // blocked before a restart (row 3, silent)
	}
	path := filepath.Join(p.Paths.Inbox, e.Name)
	complete, _ := scan.PDFComplete(path)
	if !d.run.tracker.Observe(e.Name, e.Info.Identity, now) || !complete {
		return d.deferOnce(e.Name, decide.ReasonNotStable)
	}
	if d.waitsForLLM(e) {
		d.run.waiting[e.Name] = true
		return "" // row 19, already journaled
	}
	kind, err := d.handleStable(e, path, forceDryRun)
	if errors.Is(err, errChangedSinceScan) {
		return "" // seen again at the next scan with its new identity
	}
	if err != nil {
		return d.fileError(e, err)
	}
	delete(d.run.failures, e.Name)
	d.errorCount = 0 // a successful file resets the circuit breaker (§8.3)
	if kind != decide.Defer && kind != "" {
		d.run.tracker.Forget(e.Name)
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) { // moved: a later file of that name is new
			for k := range d.run.deferred {
				if strings.HasPrefix(k, e.Name+"\x00") {
					delete(d.run.deferred, k)
				}
			}
		}
	}
	return kind
}

// deferOnce journals file_deferred once per name and reason (§15.5) and returns the outcome:
// Defer the first time, silent afterwards.
func (d *Daemon) deferOnce(name, reason string) string {
	d.run.waiting[name] = true
	key := name + "\x00" + reason
	if d.run.deferred[key] {
		return ""
	}
	d.run.deferred[key] = true
	d.runEvent("file_deferred", "", map[string]any{"original_name": name, "reason": reason})
	return decide.Defer
}

// handleStable reads, classifies, decides and moves one stable file.
func (d *Daemon) handleStable(e scan.Entry, path string, forceDryRun bool) (string, error) {
	p := d.cfg.Policy
	d.run.n++
	work := filepath.Join(d.stateDir, "tmp", d.pendingRun, strconv.Itoa(d.run.n))
	if err := os.MkdirAll(work, 0o700); err != nil {
		return "", err
	}
	defer os.RemoveAll(work)

	tooLarge := e.Info.Identity.Size > int64(p.Runtime.MaxFileSizeMB)<<20
	fileID, ftype, err := copyAndHash(path, e.Info, work, !tooLarge)
	if err != nil {
		return "", err
	}
	in := decide.Input{Stable: true, Mode: p.Runtime.Mode, TooLarge: tooLarge,
		TypeOK: ftype != "" && extract.ExtensionMatches(e.Name, ftype) && typeAllowed(p, ftype)}
	status := one[string](d, `SELECT status FROM files WHERE file_id = ?`, fileID)
	in.Blocked = status == "blocked"
	in.KnownIn = map[string]string{"archived": decide.InArchive, "review": decide.InReview, "duplicate": decide.InDuplicates}[status]
	mode := d.moveMode(forceDryRun)
	in.Memoized = mode == config.ModeDryRun && d.memoized(fileID)
	if in.Blocked || in.Memoized {
		return "", nil // rows 3 and 4: silent, so re-scans add no events
	}
	if mode == config.ModeDryRun && d.sameAsBefore(e, fileID, ftype, in, mode) {
		return "", nil // decided again after the archive has learned: nothing new to say
	}
	// Executor preconditions (§12.3 step 1) before any decision: a file that cannot move now
	// (rate limit, disk, archive volume) waits without being decided again at every scan.
	if r := d.run.exec.Precheck(executor.OpFile, mode); r != "" {
		return d.deferOnce(e.Name, r), nil
	}

	if _, err := d.runEvent("file_detected", fileID, map[string]any{"original_name": e.Name, "size": e.Info.Identity.Size, "type": string(ftype)}); err != nil {
		return "", err
	}
	var facts extract.Facts
	extracted := false
	if !in.TooLarge && in.TypeOK && in.KnownIn == "" {
		start := d.clk.Now()
		facts, err = d.run.extractor.Extract(context.Background(), work, "src."+ftype.Ext(), ftype)
		switch {
		case errors.Is(err, extract.ErrEncrypted):
			in.ExtractionFail = "encrypted"
		case errors.Is(err, extract.ErrFailed):
			in.ExtractionFail = "tool"
		case err != nil:
			return "", err
		}
		if in.ExtractionFail == "" {
			if err := extract.CacheText(filepath.Join(d.stateDir, "cache", "text"), fileID, facts.Text); err != nil {
				return "", err
			}
			if _, err := d.runEvent("extraction_done", fileID, d.extractionData(facts, start)); err != nil {
				return "", err
			}
			extracted = true
		}
	}
	s := study{fileID: fileID, name: e.Name, facts: facts, in: in}
	dec := d.study(&s, extracted)
	for _, data := range s.found {
		if _, err := d.runEvent("classification", fileID, data); err != nil {
			return "", err
		}
	}
	if dec.Kind == decide.Defer { // row 19: no decision before the model server is back
		if d.ctx.Err() != nil {
			return "", nil // the daemon is stopping
		}
		d.waitForLLM(e)
		return d.deferOnce(e.Name, dec.Reason), nil
	}
	delete(d.run.model.waiting, e.Name)
	dec = d.freeName(e, fileID, ftype, dec, facts, mode)
	if err := d.logDecision(fileID, dec, facts, mode); err != nil {
		return "", err
	}
	return d.execute(e, fileID, ftype, dec, facts, mode)
}

// sameAsBefore decides a document again, without journaling anything, after the references have
// changed, and reports whether the result is the one of its last decision. While TidySafe learns
// from a whole archive, the references change every minute; a document waiting in dry run would
// otherwise be journaled each time (§8.3, C50).
func (d *Daemon) sameAsBefore(e scan.Entry, fileID string, ftype extract.FileType, in decide.Input, mode string) bool {
	state := d.decisionState()
	if d.run.checked[fileID] == state {
		return true
	}
	if one[int](d, `SELECT COUNT(*) FROM dryrun_memo WHERE file_id = ? AND fingerprint = ?`, fileID, d.fingerprint) == 0 {
		return false // not decided yet with these settings and this version
	}
	text := d.cachedText(fileID)
	if text == "" || in.TooLarge || !in.TypeOK || in.KnownIn != "" {
		return false
	}
	var seq int64
	var kind, reason, fields, date string
	if !d.row(`SELECT seq, data->>'decision', data->>'reason', COALESCE(data->>'fields', '[]'), COALESCE(data->>'date', '') FROM events
		WHERE file_id = ? AND event = 'decision' ORDER BY seq DESC LIMIT 1`, []any{fileID}, &seq, &kind, &reason, &fields, &date) {
		return false
	}

	facts := d.factsOf(ftype, text)
	dec := d.freeName(e, fileID, ftype, d.study(&study{fileID: fileID, name: e.Name, facts: facts, in: in}, true), facts, mode)
	if dec.Kind == decide.Defer { // the model server is away: the last decision stays until it is back
		d.waitForLLM(e)
		return true
	}

	now, _ := json.Marshal(nonNil(dec.Fields))
	if dec.Kind != kind || dec.Reason != reason || string(now) != fields {
		return false
	}
	switch dec.Kind {
	case decide.File:
		req, err := d.moveRequest(e, fileID, ftype, dec, facts, mode)
		var target string
		if err != nil || len(req.Names) == 0 || !d.row(`SELECT data->>'$.dst.path' FROM events WHERE file_id = ? AND event = 'action_intent' AND seq > ?
			ORDER BY seq LIMIT 1`, []any{fileID, seq}, &target) || target != req.DstDir+"/"+req.Names[0] {
			return false
		}
	case decide.Review:
		var stored sql.NullString
		if !d.row(`SELECT proposal_json FROM review_items WHERE file_id = ? AND created_seq > ? ORDER BY created_seq LIMIT 1`, []any{fileID, seq}, &stored) {
			return false
		}
		var before *decide.Proposal
		if stored.Valid && json.Unmarshal([]byte(stored.String), &before) != nil {
			return false
		}
		if !reflect.DeepEqual(before, dec.Proposal) {
			return false
		}
	default:
		return false
	}
	d.run.checked[fileID] = state
	return true
}

// study is one look at a document: what is known about it, and what the rules, the archive and the
// model say to it. Looking journals nothing and changes nothing, so it also shows what a decision would
// be (sameAsBefore, the self-test); only handleStable journals what was found.
type study struct {
	fileID, name string
	facts        extract.Facts
	in           decide.Input
	found        []map[string]any // data of the classification events (§15.5), in order
}

// note keeps what one method says to the document.
func (s *study) note(data map[string]any) { s.found = append(s.found, data) }

// study decides a document. One that was not read (too large, encrypted, known) is not classified.
func (d *Daemon) study(s *study, extracted bool) decide.Decision {
	if extracted {
		d.classify(s)
	}
	return decide.Decide(s.in)
}

// factsOf are the facts of a document whose text was read before.
func (d *Daemon) factsOf(t extract.FileType, text string) extract.Facts {
	return extract.Facts{Type: t, Text: text, TextHead: extract.TextHead(text, d.cfg.Policy.Extraction.TextHeadChars), IBANs: extract.IBANs(text)}
}

// freeName sends a document to review whose name is taken.
func (d *Daemon) freeName(e scan.Entry, fileID string, ftype extract.FileType, dec decide.Decision, f extract.Facts, mode string) decide.Decision {
	if !d.nameTaken(e, fileID, ftype, dec, f, mode) {
		return dec
	}
	return decide.Decision{Kind: decide.Review, Reason: decide.ReasonNameTaken, Proposal: dec.Proposal, Fields: []string{"suffix"}}
}

// nameTaken: an invoice would be filed under a name that another document already has, i.e. a
// second one of the same sender, day and method. The user tells them apart with a suffix (C48);
// other documents get _2 … (§11).
func (d *Daemon) nameTaken(e scan.Entry, fileID string, ftype extract.FileType, dec decide.Decision, f extract.Facts, mode string) bool {
	if dec.Kind != decide.File || !d.cfg.Policy.HasPayment(dec.Proposal.Category) {
		return false
	}
	req, err := d.moveRequest(e, fileID, ftype, dec, f, mode)
	if err != nil || len(req.Names) == 0 {
		return false
	}
	path := filepath.Join(d.cfg.Policy.Paths.ArchiveRoot, filepath.FromSlash(req.DstDir), req.Names[0])
	if _, err := os.Lstat(path); err != nil {
		return false
	}
	sum, err := executor.FileSHA256(path)
	return err != nil || sum != fileID // the same document is a duplicate (§11)
}

// extractionData is the data of extraction_done (§15.5).
func (d *Daemon) extractionData(f extract.Facts, start time.Time) map[string]any {
	return map[string]any{
		"page_count": f.PageCount, "ocr_used": f.OCRUsed, "text_chars": len([]rune(f.Text)),
		"iban_count": len(f.IBANs), "qr_bill_found": false, "sender_keys": d.docKeys(f.IBANs, f.Text),
		"duration_ms": d.clk.Now().Sub(start).Milliseconds(), "tools": f.Tools}
}

func typeAllowed(p *config.Policy, t extract.FileType) bool {
	for _, ft := range p.FileTypes {
		if ft == string(t) {
			return true
		}
	}
	return false
}

func (d *Daemon) moveMode(forceDryRun bool) string {
	if forceDryRun {
		return config.ModeDryRun
	}
	return d.cfg.Policy.Runtime.Mode
}

// classify asks the rules, the archive and the model, in this order, and finds the dates (§10.1, §10.4).
func (d *Daemon) classify(s *study) {
	in, name, fileID, f := &s.in, s.name, s.fileID, s.facts
	p := d.cfg.Policy
	res := d.run.rules.Evaluate(rules.Doc{Text: f.Text, TextHead: f.TextHead, Filename: name, IBANs: f.IBANs})
	in.Rules = &res
	w := dates.Window{Today: d.today(), PastYears: p.Extraction.DateWindow.PastYears,
		FutureDays: p.Extraction.DateWindow.FutureDays}
	statement := false
	if res.Winner != nil {
		in.RuleDates = decide.InWindow(res.Winner.Dates(f.Text), w)
		if c, ok := p.Categories[res.Winner.Set.Category]; ok {
			statement = c.Template == "statement"
		}
		data := map[string]any{"original_name": name, "method": "rule",
			"matched_rules": res.Matched, "shadowed_rules": res.Shadowed, "rule_id": res.Winner.ID,
			"category": res.Winner.Set.Category, "issuer": res.Winner.Set.Issuer, "fingerprint": d.fingerprint}
		if p.Categories[res.Winner.Set.Category].SeparateBy != "" {
			own := d.ownScheme(res.Winner.Set.Category, fileID)
			in.DirPattern, in.NamePattern, in.NewAccount = own.Dir, own.Name, own.Dir == ""
			data["dir_pattern"], data["name_pattern"], data["scheme_ref"] = own.Dir, own.Name, own.Ref
		} else if like := d.senderScheme(res.Winner.Set.Category, res.Winner.Set.Issuer, fileID); like != (Scheme{}) {
			in.DirPattern, in.NamePattern = like.Dir, like.Name
			data["dir_pattern"], data["name_pattern"], data["scheme_ref"] = like.Dir, like.Name, like.Ref
		}
		s.note(data)
	} else if !res.Conflict {
		var hint *senderHint
		in.Archive, hint = d.archiveMatch(s)
		pr := in.Archive
		var like *foundPrecedent
		if pr == nil {
			like = d.findPrecedent(fileID, f, hint)
		}
		if pr == nil && (like == nil || like.Category == "" || like.Issuer == "") && llmEnabled(p) && d.run.asOf == nil {
			in.LLM = d.classifyLLM(s, hint, w)
			pr = &in.LLM.Proposal
		}
		if like != nil {
			in.Precedent = d.finishPrecedent(s, like, in.LLM)
			pr = in.Precedent
		}
		if pr != nil {
			c := p.Categories[pr.Category]
			statement = c.Template == "statement"
			in.NewAccount = c.SeparateBy != "" && pr.DirPattern == ""
		}
	}
	if res.Winner == nil || !res.Winner.MonthOnly() {
		in.Generic = dates.Generic(f.Text, w, statement)
	}
	switch {
	case res.Winner != nil:
		in.Payment = d.payment(res.Winner.Set.Category, res.Winner.Set.Issuer, f.Text, w)
	case in.Archive != nil:
		in.Payment = d.payment(in.Archive.Category, in.Archive.Issuer, f.Text, w)
	case in.Precedent != nil:
		in.Payment = d.payment(in.Precedent.Category, in.Precedent.Issuer, f.Text, w)
	case in.LLM != nil && in.LLM.Fail == "":
		in.Payment = d.payment(in.LLM.Proposal.Category, in.LLM.Proposal.Issuer, f.Text, w)
	}
	d.hintDate(in, fileID, f, w)
}

// hintDate looks for a date to pre-fill in review if no other source has one (§10.4, C126): that of the
// letterhead, else the one the model reads, if a rule or the archive has decided the rest and the model
// was not asked yet.
func (d *Daemon) hintDate(in *decide.Input, fileID string, f extract.Facts, w dates.Window) {
	if in.Rules.Conflict || in.Payment != nil || in.Generic.Found || in.Generic.Ambiguous || len(in.RuleDates) > 0 {
		return
	}
	if r := dates.Letterhead(f.TextHead, w); r.Found {
		in.DateHint, in.DateHintSource = &r.Date, decide.DateFromLetterhead
		return
	}
	if in.LLM != nil || in.Archive == nil && in.Rules.Winner == nil || !llmEnabled(d.cfg.Policy) || d.run.asOf != nil {
		return
	}
	res, err := d.askLLM(fileID, llm.Input{Today: w.Today.String(), Text: f.Text, Categories: LLMCategories(d.cfg.Policy)})
	if err != nil {
		return // the document goes to review anyway, without a date
	}
	if out, _, _ := GroundLLM(d.cfg.Policy, f.Text, res.Output, w); out.Date != nil {
		in.DateHint, in.DateHintSource = out.Date, decide.DateFromLLM
	}
}

// senderScheme is the learned scheme of the sender's latest reference of the category, for a document
// a rule decided (§10.8, C116): the rule says what it is, the archive where such documents are.
// Empty if that reference follows the category's defaults, or if there is none.
func (d *Daemon) senderScheme(category, issuer, fileID string) Scheme {
	refs, err := d.queryRefs(`FROM files f WHERE f.file_id != ? AND f.category = ? AND `+refWhere+`
		ORDER BY COALESCE(f.doc_date, '') DESC, f.archived_seq DESC`, fileID, category)
	if err != nil {
		d.log.Warn("scheme of the sender not looked up", "file_id", fileID, "error", errorCode(err))
		return Scheme{}
	}
	if refs = ofIssuer(refs, issuerKey(issuer)); len(refs) == 0 || refs[0].dirPattern == "" && refs[0].namePattern == "" {
		return Scheme{}
	}
	return Scheme{Dir: refs[0].dirPattern, Name: refs[0].namePattern, Ref: refs[0].fileID}
}

// ownScheme is the scheme of the document's account or client in a category with separate_by;
// empty if there is none. The keys of the document are in the index since extraction_done.
func (d *Daemon) ownScheme(category, fileID string) Scheme {
	own, err := ownSchemes(d.ix.DB(), d.cfg.Policy, fileID, d.before())
	d.readOK(err)
	return own[category]
}

func (d *Daemon) logDecision(fileID string, dec decide.Decision, f extract.Facts, mode string) error {
	data := map[string]any{"decision": dec.Kind, "reason": dec.Reason, "fields": nonNil(dec.Fields), "mode": mode,
		"date": "", "date_source": "", "account": "", "issuer_text": ""}
	if dec.Detail != "" {
		data["detail"] = dec.Detail
	}
	if p := dec.Proposal; p != nil {
		data["date"], data["date_source"], data["issuer_text"] = p.Date, p.DateSource, p.IssuerText
		data["account"] = strings.TrimPrefix(accountLabel(f.IBANs, d.cfg.Policy.Accounts), "_")
		if p.Payment != "" {
			data["payment"] = p.Payment
		}
	}
	_, err := d.runEvent("decision", fileID, data)
	return err
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func accountLabel(ibans []string, accounts map[string]string) string {
	label, n := "", 0
	for _, i := range ibans {
		if l, ok := accounts[i]; ok {
			label, n = l, n+1
		}
	}
	if n != 1 {
		return ""
	}
	return label
}

// execute hands the decision to the executor (§12.1, §13): file → archive, review → review/,
// duplicate → duplicates/, and returns the outcome kind. Review decisions get a review item
// (virtual in dry run, §14.1). Executor outcomes (§10.6): a deferred move waits (file_deferred
// once); a changed source is seen again at the next scan; name_exhausted and action_failed
// send the file to review with the proposal; an identical file already at the target sends it
// to duplicates (§11).
func (d *Daemon) execute(e scan.Entry, fileID string, ftype extract.FileType, dec decide.Decision, f extract.Facts, mode string) (string, error) {
	req, err := d.moveRequest(e, fileID, ftype, dec, f, mode)
	if err != nil || req.Op == "" {
		return dec.Kind, err
	}
	res, err := d.move(req)
	if err != nil {
		return "", err
	}
	switch res.Status {
	case executor.StatusOK, executor.StatusDryRun:
		if dec.Kind == decide.Review {
			return dec.Kind, d.reviewCreated(fileID, dec, res.Status == executor.StatusDryRun)
		}
		return dec.Kind, nil
	case executor.StatusDeferred:
		return d.deferOnce(e.Name, res.Reason), nil
	case executor.StatusRejected:
		if res.Reason == executor.ReasonContentChanged {
			return "", nil // the file changed after the scan: decided again with its new identity
		}
	case "": // halted by a verification failure
		return "", nil
	}
	if req.Op != executor.OpFile {
		return "", fmt.Errorf("pipeline: %s: %s %s", req.Op, res.Status, res.Reason) // per-file error (§12.6)
	}
	// The archive move did not happen: duplicates or review, with their own intent and result.
	if res.Status == executor.StatusDuplicate {
		return d.execute(e, fileID, ftype, decide.Decision{Kind: decide.Duplicate, Reason: decide.ReasonDuplicateArchive}, f, mode)
	}
	reason := res.Reason
	if reason == "" {
		reason = executor.ReasonActionFailed
	}
	return d.execute(e, fileID, ftype, decide.Decision{Kind: decide.Review, Reason: reason, Proposal: dec.Proposal}, f, mode)
}

// move runs the executor. A verification failure halts (§12.3 step 9) and yields an empty status; a move
// without a result halts, too (step 8).
func (d *Daemon) move(req executor.MoveRequest) (executor.MoveResult, error) {
	res, err := d.run.exec.Move(req)
	d.checkMove()
	if errors.Is(err, executor.ErrVerify) {
		d.halt(HaltRecoveryConflict, "verify_failed")
		return executor.MoveResult{}, nil
	}
	return res, err
}

// moveRequest builds the executor request for a decision; Op is "" when nothing moves.
func (d *Daemon) moveRequest(e scan.Entry, fileID string, ftype extract.FileType, dec decide.Decision, f extract.Facts, mode string) (executor.MoveRequest, error) {
	p := d.cfg.Policy
	req := executor.MoveRequest{FileID: fileID, Src: executor.Loc{Root: executor.RootInbox, Path: e.Name}, Expect: e.Info.Identity, Mode: mode}
	ext := string(ftype.Ext())
	if ftype == "" {
		ext = strings.TrimPrefix(strings.ToLower(filepath.Ext(e.Name)), ".")
	}
	switch dec.Kind {
	case decide.File:
		pr := dec.Proposal
		date, _ := dates.Parse(pr.Date)
		params := withScheme(p, naming.Params{Category: pr.Category, Issuer: pr.Issuer, Date: date, Year: folderYear(p, pr.Category, f.Text, date), IBANs: f.IBANs, Payment: pr.Payment, Ext: ext},
			pr.DirPattern, pr.NamePattern)
		names, err := executor.Names(func(suffix string) (string, error) {
			q := params
			q.Suffix = suffix
			_, n, err := naming.Target(q)
			return n, err
		})
		if err != nil {
			return req, err
		}
		dir, _, _ := naming.Target(params)
		req.Op, req.DstDir, req.Names = executor.OpFile, dir, names
	case decide.Review:
		req.Op, req.Names = executor.OpToReview, []string{naming.ReviewName(fileID, e.Name, ext)}
	case decide.Duplicate:
		req.Op, req.Names = executor.OpToDuplicates, []string{naming.ReviewName(fileID, e.Name, ext)}
	}
	return req, nil
}

// reviewCreated journals a review item (§14.1): IDs rv- + 6 digits, virtual in dry run.
func (d *Daemon) reviewCreated(fileID string, dec decide.Decision, virtual bool) error {
	reviewID, err := d.nextReviewID()
	if err != nil {
		return err
	}
	var proposal any
	if dec.Proposal != nil {
		proposal = dec.Proposal
	}
	_, err = d.runEvent("review_created", fileID, map[string]any{"review_id": reviewID,
		"reason": dec.Reason, "fields": nonNil(dec.Fields), "proposal": proposal, "virtual": virtual})
	return err
}

// memoized: a dry-run decision exists for this file, fingerprint and refs_version (§8.3, §10.8).
func (d *Daemon) memoized(fileID string) bool {
	refs, _ := strconv.ParseInt(d.refsVersion(), 10, 64)
	return one[int](d, `SELECT COUNT(*) FROM dryrun_memo WHERE file_id = ? AND fingerprint = ? AND refs_version = ?`, fileID, d.fingerprint, refs) > 0
}

// refsVersion changes with the references of the archive match (§10.8).
func (d *Daemon) refsVersion() string {
	return one[string](d, `SELECT value FROM meta WHERE key = 'refs_version'`)
}

// senderKeys computes the IBAN sender key (§10.8): exactly one IBAN that is not an own account,
// stored as hex(HMAC-SHA256(sender_key, "iban:" + IBAN)). QR-bill keys come with M4.
func (d *Daemon) senderKeys(ibans []string) []map[string]any {
	var foreign []string
	for _, i := range ibans {
		if _, own := d.cfg.Policy.Accounts[i]; !own {
			foreign = append(foreign, i)
		}
	}
	if len(foreign) != 1 {
		return []map[string]any{}
	}
	m := hmac.New(sha256.New, d.run.senderKey)
	m.Write([]byte("iban:" + foreign[0]))
	return []map[string]any{{"kind": "iban", "hash": hex.EncodeToString(m.Sum(nil))}}
}

// errChangedSinceScan: the file at the inbox path is not the one the scan saw (replaced or
// still written). It is treated as not stable: the next scan looks again.
var errChangedSinceScan = errors.New("pipeline: file changed since the scan")

// copyAndHash opens the inbox file without following links (O_NOFOLLOW), checks that it is still
// the file the scan saw, and hashes it while copying it to work/src.<ext> (§8.3). Too large files
// are only hashed. It returns the file_id and the type from the magic bytes ("" if unsupported).
func copyAndHash(path string, seen fsx.Info, work string, copyIt bool) (string, extract.FileType, error) {
	f, err := openNoFollow(path)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", "", err
	}
	info, err := fsx.InfoOf(fi)
	if err != nil {
		return "", "", err
	}
	if info.Identity != seen.Identity || !info.Regular() {
		return "", "", errChangedSinceScan
	}
	head := make([]byte, 16)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	ftype := extract.DetectType(head)
	h := sha256.New()
	h.Write(head)
	var w io.Writer = h
	if copyIt && ftype != "" {
		dst, err := os.OpenFile(filepath.Join(work, "src."+ftype.Ext()), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return "", "", err
		}
		defer dst.Close()
		if _, err := dst.Write(head); err != nil {
			return "", "", err
		}
		w = io.MultiWriter(h, dst)
	}
	if _, err := io.Copy(w, f); err != nil {
		return "", "", err
	}
	return hex.EncodeToString(h.Sum(nil)), ftype, nil
}
