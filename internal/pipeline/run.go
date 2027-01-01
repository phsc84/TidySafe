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
	"github.com/phsc84/tidysafe/internal/journal/event"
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
	evalModel    bool                 // self-test: ask the language model too (C263)
	noPreview    map[string]bool      // documents the tools cannot render (§18.6.3)
	noWords      map[string]bool      // documents whose words cannot be read (§9.2, C245)
	keepTrash    map[string]bool      // files in the trash that are not the document any more (§12.8)
	dueSince     map[string]time.Time // files in the trash whose time is over → since when (§12.8)
	notThere     map[string]int       // archived documents not at their place → sync.passes when that was seen (§12.7)
	cacheChecked time.Time            // last look for texts without a document (§12.7)
	waitSince    map[string]time.Time // inbox name → deferred since
	seeded       bool                 // the rate limiter knows the moves from before the start
	sync         syncState
	keys         keyCheck
	n            int // per-file tmp dir counter
}

type failure struct {
	identity  fsx.Identity // of the file that failed
	attempts  int
	next      time.Time
	fileID    string // known once the file was hashed for the step to review
	escalated bool   // the one to_review (action_failed) has been done
	intentSeq int64  // its intent, referenced by the blocked result
	blocked   bool
}

// RunCounts are the counts of run_finished (§15.5).
type RunCounts = event.RunCounts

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
	x := &extract.Extractor{Runner: toolRunner(self, p), Opts: ExtractOptions(p)}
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
		noPreview: map[string]bool{}, noWords: map[string]bool{}, keepTrash: map[string]bool{}, texts: newArchiveTexts(), model: newModelState(), checked: map[string]string{},
		waitSince: map[string]time.Time{}, notThere: map[string]int{},
		keys: keyCheck{due: true}, sync: syncState{hashes: map[string]hashedFile{}, tried: map[string]bool{}, unreadable: map[string]bool{}}}
	if err := d.loadRules(); err != nil {
		return err
	}
	return nil
}

func toolRunner(self string, p *config.Policy) *extract.Runner {
	t := p.Extraction.Timeout.D()
	return &extract.Runner{Self: self, Timeout: t, CPUSeconds: int(t.Seconds()), FileSizeBytes: extract.ToolFileSize}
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
	if d.configBad {
		d.policyStamp = stamp{} // the policy may have been refused because of the old rules (C183)
	}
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
	d.reloadRules()
	if !d.checkKeys() {
		return res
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
		d.runEvent("", event.FileSkipped{OriginalName: s.Name, Reason: s.Reason})
		res.Counts.Skipped++
	}
	d.checkReview()
	d.run.tracker.Retain(listing.Files)
	processed := 0
	for _, e := range listing.Files {
		d.runQuick()
		if processed >= p.Runtime.MaxFilesPerRun || d.halted != nil || d.ctx.Err() != nil {
			break
		}
		if processed > 0 && len(d.queue) > 0 { // the user does not wait for a whole inbox (§5.2)
			d.scanAgain()
			break
		}
		d.checkKillSwitch()
		if d.killSwitch {
			break
		}
		if count(&res.Counts, d.processFile(e, forceDryRun)) {
			processed++
		}
	}
	if d.currentRun != "" {
		d.runEvent("", event.RunFinished{DurationMS: d.clk.Now().Sub(start).Milliseconds(), Counts: res.Counts})
		res.RunID = d.currentRun
	}
	return res
}

// reloadRules reads the rules file again if it was changed.
func (d *Daemon) reloadRules() {
	if statStamp(filepath.Join(d.cfg.Policy.Paths.RulesRepo, RulesFile)) == d.rulesStamp {
		return
	}
	if err := d.loadRules(); err != nil {
		d.appendEvent("", event.ConfigRejected{File: RulesFile, Error: err.Error()})
	} else {
		d.logConfigLoaded("rules_change")
	}
}

// count adds what became of a file; false if there is nothing to say about it (memoized, blocked,
// waiting for a retry).
func count(c *RunCounts, outcome string) bool {
	switch outcome {
	case "":
		return false
	case decide.File:
		c.Filed++
	case decide.Review:
		c.Review++
	case decide.Duplicate:
		c.Duplicate++
	case decide.Defer:
		c.Deferred++
	case "error":
		c.Errors++
	default:
		c.Skipped++
	}
	return true
}

// runEvent appends a daemon event of the current run, starting the run first if needed.
func (d *Daemon) runEvent(fileID string, data event.Data) (journal.Record, error) {
	if d.currentRun == "" && d.pendingRun != "" {
		d.currentRun = d.pendingRun
		if _, err := d.appendAs(journal.Event{Actor: journal.ActorDaemon, RunID: d.currentRun,
			Data: event.RunStarted{Trigger: d.pendingTrigger}}); err != nil {
			return journal.Record{}, err
		}
	}
	return d.appendAs(journal.Event{Actor: journal.ActorDaemon, RunID: d.currentRun, FileID: fileID, Data: data})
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
	path := filepath.Join(p.Paths.Inbox, e.Name)
	if d.heldBack(e, path, now) {
		return ""
	}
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
	d.runEvent("", event.FileDeferred{OriginalName: name, Reason: reason})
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
	mode := d.moveMode(forceDryRun)
	if d.nothingNew(&in, e, fileID, ftype, mode) {
		return "", nil
	}
	// Executor preconditions (§12.3 step 1) before any decision: a file that cannot move now
	// (rate limit, disk, archive volume) waits without being decided again at every scan.
	if r := d.run.exec.Precheck(executor.OpFile, mode); r != "" {
		return d.deferOnce(e.Name, r), nil
	}
	if d.archiveChanged(&in, fileID, e.Info.Identity.Size) {
		return d.deferOnce(e.Name, decide.ReasonArchiveChanged), nil
	}

	if _, err := d.runEvent(fileID, event.FileDetected{OriginalName: e.Name, Size: e.Info.Identity.Size, Type: string(ftype)}); err != nil {
		return "", err
	}
	s := study{fileID: fileID, name: e.Name, in: in}
	extracted := false
	if !in.TooLarge && in.TypeOK && in.KnownIn == "" {
		if extracted, err = d.read(&s, work, ftype); err != nil {
			return "", err
		}
	}
	dec := d.study(&s, extracted)
	for _, data := range s.found {
		if _, err := d.runEvent(fileID, data); err != nil {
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
	dec = d.freeName(e, fileID, ftype, dec, s.facts, mode)
	if err := d.logDecision(fileID, dec, s.facts, mode); err != nil {
		return "", err
	}
	return d.execute(e, fileID, ftype, dec, s.facts, mode)
}

// nothingNew adds what is known of the document to in. true: it is blocked, or was decided before
// with the same result, so it is passed over in silence and re-scans add no events.
func (d *Daemon) nothingNew(in *decide.Input, e scan.Entry, fileID string, ftype extract.FileType, mode string) bool {
	status := one[string](d, `SELECT status FROM files WHERE file_id = ?`, fileID)
	in.Blocked = status == "blocked"
	in.KnownIn = map[string]string{"archived": decide.InArchive, "review": decide.InReview, "duplicate": decide.InDuplicates}[status]
	in.Memoized = mode == config.ModeDryRun && d.memoized(fileID)
	return in.Blocked || in.Memoized || // rows 3 and 4
		mode == config.ModeDryRun && d.sameAsBefore(e, fileID, ftype, *in, mode) // the archive has learned, but nothing changes
}

// archiveChanged: the index has this content in the archive, but it is not there. The user has moved or
// deleted the file, and the reconciliation, which is due at once, finds out which. The document waits for
// that: called a duplicate, it would be put away although no other one exists (C158). If a whole pass
// does not explain it, or if there is no reconciliation, it is a new document. So is one whose copy in
// duplicates/ is gone, a folder nobody reconciles, and one whose twin in review/ is still missing, or
// another file, at the next scan: a scan can take minutes, and the user goes on working meanwhile (C177).
func (d *Daemon) archiveChanged(in *decide.Input, fileID string, size int64) (wait bool) {
	if in.KnownIn == "" || d.ingestKnown(fileID, size) {
		delete(d.run.notThere, fileID)
		return false
	}
	since, seen := d.run.notThere[fileID]
	switch {
	case in.KnownIn == decide.InReview && !seen: // the next scan begins with a look into review/ (C177)
		d.run.notThere[fileID] = d.run.sync.passes
		return true
	case in.KnownIn == decide.InArchive && d.cfg.Policy.ArchiveSync.Enabled && (!seen || since == d.run.sync.passes):
		d.run.notThere[fileID], d.run.sync.next = d.run.sync.passes, time.Time{}
		return true
	}
	delete(d.run.notThere, fileID)
	if in.KnownIn == decide.InReview {
		d.closeReplaced(fileID)
	}
	in.KnownIn = ""
	return false
}

// read extracts the text of the copy in work and records that. A document that cannot be read is
// no error: s says why.
func (d *Daemon) read(s *study, work string, ftype extract.FileType) (extracted bool, err error) {
	start := d.clk.Now()
	s.facts, err = d.run.extractor.Extract(context.Background(), work, "src."+ftype.Ext(), ftype)
	switch {
	case errors.Is(err, extract.ErrEncrypted):
		s.in.ExtractionFail = "encrypted"
		return false, nil
	case errors.Is(err, extract.ErrFailed):
		d.log.Warn("document not readable", "file_id", s.fileID, "reason", err.Error()) // the tool and how it ended
		s.in.ExtractionFail = "tool"
		return false, nil
	case err != nil:
		return false, err
	}
	if err := extract.CacheText(filepath.Join(d.stateDir, "cache", "text"), s.fileID, s.facts.Text); err != nil {
		return false, err
	}
	_, err = d.runEvent(s.fileID, d.extractionData(s.facts, start))
	return err == nil, err
}

// extractionData is the data of extraction_done (§15.5).
func (d *Daemon) extractionData(f extract.Facts, start time.Time) event.ExtractionDone {
	return event.ExtractionDone{PageCount: f.PageCount, OCRUsed: f.OCRUsed, TextChars: len([]rune(f.Text)), IBANCount: len(f.IBANs),
		SenderKeys: d.docKeys(f.IBANs, f.Text), DurationMS: d.clk.Now().Sub(start).Milliseconds(), Tools: f.Tools}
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
