package pipeline

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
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

// extractionData is the data of extraction_done (§15.5).
func (d *Daemon) extractionData(f extract.Facts, start time.Time) map[string]any {
	return map[string]any{
		"page_count": f.PageCount, "ocr_used": f.OCRUsed, "text_chars": len([]rune(f.Text)),
		"iban_count": len(f.IBANs), "qr_bill_found": false, "sender_keys": d.docKeys(f.IBANs, f.Text),
		"duration_ms": d.clk.Now().Sub(start).Milliseconds(), "tools": f.Tools}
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
