package executor

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"time"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/fsx/mutate"
	"github.com/phsc84/tidysafe/internal/journal"
)

// Root names (§5.3).
const (
	RootInbox      = "inbox"
	RootReview     = "review"
	RootDuplicates = "duplicates"
	RootArchive    = "archive_root"
	RootTrash      = "trash" // TrashDir below review (C143)
)

// TrashDir is the folder of the trash in the review folder: on the same volume, and of the daemon only.
const TrashDir = ".trash"

// Operations (§12.1).
const (
	OpFile         = "file"
	OpToReview     = "to_review"
	OpToDuplicates = "to_duplicates"
	OpResolve      = "resolve"
	OpUndo         = "undo"
	OpDelete       = "delete"  // the user deleted a waiting document
	OpReturn       = "return"  // the user has it back in Downloads
	OpRestore      = "restore" // the user took it out of the trash
	OpPurge        = "purge"   // its time in the trash is over: the only removal (I2)
)

// Result statuses (§15.5 action_result) and executor outcomes.
const (
	StatusOK        = "ok"
	StatusDryRun    = "dry_run"
	StatusCollision = "collision"
	StatusFailed    = "failed"
	StatusDeferred  = "deferred" // precondition not met; nothing written (§12.3 step 1)
	StatusRejected  = "rejected" // source check failed; nothing written (§12.3 step 2)
	// StatusDuplicate: an identical file already holds a candidate name in the archive folder
	// (§11, duplicate flow); nothing written.
	StatusDuplicate = "duplicate"
)

// Executor reasons (§10.6).
const (
	ReasonRateLimited        = "rate_limited"
	ReasonArchiveUnavailable = "archive_unavailable"
	ReasonDiskLow            = "disk_low"
	ReasonHalted             = "halted"
	ReasonKillSwitch         = "kill_switch"
	ReasonNameExhausted      = "name_exhausted"
	ReasonContentChanged     = "content_changed"
	ReasonActionFailed       = "action_failed"
	// ReasonNotWanted: the place differs from the one the user saw; nothing written (C137).
	ReasonNotWanted = "not_wanted"
)

// allowed is the closed action set of I1: op → (source root, destination root).
var allowed = map[string][2]string{
	OpFile:         {RootInbox, RootArchive},
	OpToReview:     {RootInbox, RootReview},
	OpToDuplicates: {RootInbox, RootDuplicates},
	OpResolve:      {RootReview, RootArchive},
	OpUndo:         {RootArchive, RootReview},
	OpDelete:       {RootReview, RootTrash},
	OpReturn:       {RootReview, RootTrash},
	OpRestore:      {RootTrash, RootReview},
}

// rateLimited ops count against max_moves_per_hour; user ops do not (§12.1).
var rateLimited = map[string]bool{OpFile: true, OpToReview: true, OpToDuplicates: true}

var (
	// ErrNotAllowed: the op or its roots are outside the closed action set (I1).
	ErrNotAllowed = errors.New("executor: operation not allowed")
	// ErrVerify: after the rename the destination is not the expected file. The daemon halts
	// (recovery_conflict); the file stays where it is for inspection (I2).
	ErrVerify = errors.New("executor: verification after the move failed")
)

// Loc is a location relative to a root (§5.3).
type Loc struct {
	Root string `json:"root"`
	Path string `json:"path"`
}

// MoveRequest asks for one move (§5.4).
type MoveRequest struct {
	Op      string
	FileID  string
	Src     Loc
	Expect  fsx.Identity
	DstDir  string   // folder relative to the destination root ("" = the root itself)
	Names   []string // candidate file names in order (name, name_2, …); the first free one is used
	Mode    string   // dry_run, supervised, live
	Actor   string   // journal.ActorDaemon or journal.ActorUser
	ActorID string
	// Wanted, when set, has to agree to the place in the archive before anything is written: the user
	// has seen where the document goes, and it goes there or nowhere (SPEC-gui §18.6.3, C137).
	Wanted func(dst Loc) bool
}

// MoveResult is the outcome.
type MoveResult struct {
	Status    string
	Reason    string // for deferred, rejected and failed
	Dst       Loc
	IntentSeq int64
}

// Gate reports why no move may happen now ("" = go): halted or kill switch (§12.3 step 1).
type Gate func() string

// Executor performs moves (§12). It is used by the worker only (§5.2).
type Executor struct {
	Roots         map[string]string // root name → absolute path
	ArchiveRootID string
	InArchive     func(dir string) bool // folders of archive_root that may be a destination; nil: all (C41)
	MinFreeMB     uint64
	Append        func(journal.Event) (journal.Record, error) // journal + index (I7)
	Gate          Gate
	Clock         clock.Clock
	Rate          *RateLimiter
	// Volume checks before every move (S3, S4); replaceable in tests.
	CheckVolume func() error
	FreeMB      func() (uint64, error)
	// SyncDir makes a rename durable (step 8); replaceable in tests.
	SyncDir func(dir string) error

	unfinished int64 // the intent without a result, 0 if there is none
}

// Unfinished is the number of the action_intent whose move or removal ended without a result, by an error
// or a panic; 0 if there is none. It is not certain then where the document is (I7).
func (x *Executor) Unfinished() int64 { return x.unfinished }

// intend journals the action_intent of a move or removal; the intent is unfinished until done.
func (x *Executor) intend(ev journal.Event) (journal.Record, error) {
	ev.Event = "action_intent"
	rec, err := x.Append(ev)
	if err == nil {
		x.unfinished = rec.Seq
	}
	return rec, err
}

// done journals the action_result.
func (x *Executor) done(ev journal.Event) error {
	ev.Event = "action_result"
	_, err := x.Append(ev)
	if err == nil {
		x.unfinished = 0
	}
	return err
}

// New returns an executor with the real volume checks.
func New(roots map[string]string, archiveID string, minFreeMB uint64, maxPerHour int, appendFn func(journal.Event) (journal.Record, error), gate Gate, clk clock.Clock) *Executor {
	x := &Executor{Roots: roots, ArchiveRootID: archiveID, MinFreeMB: minFreeMB, Append: appendFn, Gate: gate, Clock: clk,
		Rate: NewRateLimiter(maxPerHour), SyncDir: mutate.SyncDir}
	x.CheckVolume = func() error {
		if err := fsx.CheckMarker(roots[RootArchive], archiveID); err != nil {
			return err
		}
		return fsx.CheckSameAPFS(roots[RootInbox], roots[RootReview], roots[RootDuplicates], roots[RootArchive])
	}
	x.FreeMB = func() (uint64, error) {
		v, err := fsx.VolumeOf(roots[RootArchive])
		return v.FreeMB, err
	}
	return x
}

func (x *Executor) abs(l Loc) (string, error) {
	root, ok := x.Roots[l.Root]
	if !ok {
		return "", fmt.Errorf("%w: unknown root %q", ErrNotAllowed, l.Root)
	}
	if l.Path == "" {
		return root, nil
	}
	return fsx.Join(root, l.Path)
}

func identityData(id fsx.Identity) map[string]any {
	return map[string]any{"dev": id.Dev, "ino": id.Ino, "size": id.Size}
}

// Move runs the move sequence of §12.3.
func (x *Executor) Move(req MoveRequest) (MoveResult, error) {
	roots, ok := allowed[req.Op]
	if !ok || req.Src.Root != roots[0] {
		return MoveResult{}, fmt.Errorf("%w: %s from %s", ErrNotAllowed, req.Op, req.Src.Root)
	}
	dstRoot := roots[1]
	if len(req.Names) == 0 {
		return MoveResult{}, errors.New("executor: no candidate names")
	}

	// 1. Preconditions: nothing is written when they fail.
	if r := x.Precheck(req.Op, req.Mode); r != "" {
		return MoveResult{Status: StatusDeferred, Reason: r}, nil
	}

	// 2. Source check: regular, one link, the identity the decision was made on (I3).
	src, err := x.abs(req.Src)
	if err != nil {
		return MoveResult{}, err
	}
	reject := ReasonContentChanged
	if req.Src.Root != RootInbox {
		reject = ReasonActionFailed
	}
	info, err := fsx.Lstat(src)
	if err != nil || !info.Regular() || info.Nlink != 1 || info.Identity != req.Expect {
		return MoveResult{Status: StatusRejected, Reason: reject}, nil
	}

	if dstRoot == RootArchive && x.InArchive != nil && !x.InArchive(req.DstDir) {
		return MoveResult{Status: StatusRejected, Reason: ReasonActionFailed}, nil
	}

	if req.Wanted != nil { // before a folder is created; checked again for the final name
		dir, err := x.abs(Loc{Root: dstRoot, Path: req.DstDir})
		if err != nil {
			return MoveResult{}, err
		}
		if name, ok, _ := freeName(dir, req.Names, nil, false, ""); ok && !req.Wanted(Loc{Root: dstRoot, Path: path.Join(req.DstDir, name)}) {
			return MoveResult{Status: StatusRejected, Reason: ReasonNotWanted}, nil
		}
	}

	// 3. Destination folder: created only for real moves (dry run changes nothing).
	dstRootPath := x.Roots[dstRoot]
	dstDirPath := dstRootPath
	if req.DstDir != "" {
		if err := fsx.CheckDirChain(dstRootPath, req.DstDir); err != nil {
			return MoveResult{Status: StatusRejected, Reason: ReasonActionFailed}, nil
		}
		dstDirPath, _ = fsx.Join(dstRootPath, req.DstDir)
		if req.Mode != "dry_run" {
			created, err := mutate.Mkdir(dstRootPath, req.DstDir)
			for _, c := range created {
				if _, aerr := x.Append(journal.Event{Event: "mkdir", Actor: journal.ActorDaemon,
					Data: map[string]any{"dir": Loc{Root: dstRoot, Path: c}}}); aerr != nil {
					return MoveResult{}, aerr
				}
			}
			if err != nil {
				return MoveResult{Status: StatusRejected, Reason: ReasonActionFailed}, nil
			}
		}
	}

	if dstRoot == RootTrash && req.Mode != "dry_run" { // made with the first document
		created, err := mutate.Mkdir(x.Roots[RootReview], TrashDir)
		for _, c := range created {
			if _, aerr := x.Append(journal.Event{Event: "mkdir", Actor: journal.ActorDaemon,
				Data: map[string]any{"dir": Loc{Root: RootReview, Path: c}}}); aerr != nil {
				return MoveResult{}, aerr
			}
		}
		if err != nil {
			return MoveResult{Status: StatusRejected, Reason: ReasonActionFailed}, nil
		}
	}

	actor := req.Actor
	if actor == "" {
		actor = journal.ActorDaemon
	}
	tried := map[string]bool{}
	for attempt := 0; attempt < 3; attempt++ {
		// 4. Name: the first candidate not present in the folder (case-insensitive, §11).
		name, ok, dup := freeName(dstDirPath, req.Names, tried, dstRoot == RootArchive, req.FileID)
		if dup {
			return MoveResult{Status: StatusDuplicate}, nil
		}
		if !ok {
			return MoveResult{Status: StatusFailed, Reason: ReasonNameExhausted}, nil
		}
		tried[nameKey(name)] = true
		dst := Loc{Root: dstRoot, Path: path.Join(req.DstDir, name)}
		if req.Wanted != nil && !req.Wanted(dst) {
			return MoveResult{Status: StatusRejected, Reason: ReasonNotWanted}, nil
		}
		dstPath, err := x.abs(dst)
		if err != nil {
			return MoveResult{}, err
		}

		// 5. Log before act (I7): the intent is fsynced by the journal.
		intent, err := x.intend(journal.Event{Actor: actor, ActorID: req.ActorID, FileID: req.FileID,
			Data: map[string]any{"op": req.Op, "src": req.Src, "dst": dst, "mode": req.Mode, "expect": identityData(req.Expect)}})
		if err != nil {
			return MoveResult{}, err
		}
		crashAt("after_intent")
		result := func(status string, extra map[string]any) error {
			data := map[string]any{"intent_seq": intent.Seq, "op": req.Op, "status": status, "dst": dst}
			for k, v := range extra {
				data[k] = v
			}
			return x.done(journal.Event{Actor: actor, ActorID: req.ActorID, FileID: req.FileID, Data: data})
		}

		// 6. Dry run: record and stop.
		if req.Mode == "dry_run" {
			if err := result(StatusDryRun, nil); err != nil {
				return MoveResult{}, err
			}
			return MoveResult{Status: StatusDryRun, Dst: dst, IntentSeq: intent.Seq}, nil
		}

		// 7. No-replace rename (I2).
		if err := mutate.RenameNoReplace(src, dstPath); err != nil {
			if errors.Is(err, mutate.ErrExist) {
				if err := result(StatusCollision, nil); err != nil {
					return MoveResult{}, err
				}
				continue // back to step 4
			}
			if rerr := result(StatusFailed, map[string]any{"error": map[string]any{"code": "rename"}}); rerr != nil {
				return MoveResult{}, rerr
			}
			return MoveResult{Status: StatusFailed, Reason: ReasonActionFailed, IntentSeq: intent.Seq}, nil
		}
		crashAt("after_rename")

		// 8. Make the rename durable. If that fails, the intent stays without a result: the daemon halts, and
		// the recovery finds out what is on the disk (§12.5).
		if err := x.SyncDir(filepath.Dir(src)); err != nil {
			return MoveResult{}, err
		}
		if err := x.SyncDir(dstDirPath); err != nil {
			return MoveResult{}, err
		}

		// 9. Verify: the same file (dev, ino, size) with the same content.
		got, err := fsx.Lstat(dstPath)
		sum, herr := FileSHA256(dstPath)
		if err != nil || !got.Regular() || got.Identity.Dev != req.Expect.Dev || got.Identity.Ino != req.Expect.Ino ||
			got.Identity.Size != req.Expect.Size || herr != nil || sum != req.FileID {
			if rerr := result(StatusFailed, map[string]any{"error": map[string]any{"code": "verify_failed"}}); rerr != nil {
				return MoveResult{}, rerr
			}
			return MoveResult{Status: StatusFailed, Reason: ReasonContentChanged, Dst: dst, IntentSeq: intent.Seq}, ErrVerify
		}
		crashAt("before_result")

		// 10. Result; the index projects the new location (§16.3).
		if err := result(StatusOK, map[string]any{"dst_size": got.Identity.Size, "rehash_ok": true}); err != nil {
			return MoveResult{}, err
		}
		if rateLimited[req.Op] {
			x.Rate.Record(x.Clock.Now())
		}
		return MoveResult{Status: StatusOK, Dst: dst, IntentSeq: intent.Seq}, nil
	}
	return MoveResult{Status: StatusFailed, Reason: ReasonActionFailed}, nil // 3 collisions
}

// Purge removes a document from the trash for good (op purge, §12.8). It is the only place where a
// document of the user is removed, and it takes nothing but a file name in the trash. The file must be
// a regular file with one link and the content fileID; otherwise it stays (StatusRejected). A file that
// is already gone counts as removed.
// actor is the daemon after 30 days, or the user who empties the bin.
func (x *Executor) Purge(fileID, name, actor, actorID string) (MoveResult, error) {
	if r := x.Gate(); r != "" {
		return MoveResult{Status: StatusDeferred, Reason: r}, nil
	}
	if x.CheckVolume() != nil { // on a volume that is not there every file is missing
		return MoveResult{Status: StatusDeferred, Reason: ReasonArchiveUnavailable}, nil
	}
	src := Loc{Root: RootTrash, Path: name}
	p, err := x.abs(src)
	if err != nil {
		return MoveResult{}, err
	}
	if err := fsx.CheckDirChain(x.Roots[RootReview], TrashDir); err != nil {
		return MoveResult{Status: StatusRejected, Reason: ReasonActionFailed}, nil
	}
	info, err := fsx.Lstat(p)
	missing := errors.Is(err, fs.ErrNotExist)
	if !missing && (err != nil || !info.Regular() || info.Nlink != 1 || !sameContent(p, fileID)) {
		return MoveResult{Status: StatusRejected, Reason: ReasonContentChanged}, nil
	}
	intent, err := x.intend(journal.Event{Actor: actor, ActorID: actorID, FileID: fileID,
		Data: map[string]any{"op": OpPurge, "src": src, "dst": nil, "mode": "", "expect": identityData(info.Identity)}})
	if err != nil {
		return MoveResult{}, err
	}
	crashAt("after_intent")
	data := map[string]any{"intent_seq": intent.Seq, "op": OpPurge, "status": StatusOK, "src": src, "dst": nil}
	if !missing {
		if err := mutate.RemoveTrashed(x.Roots[RootTrash], name); err != nil {
			data["status"], data["error"] = StatusFailed, map[string]any{"code": "remove"}
		}
	}
	crashAt("before_result")
	if err := x.done(journal.Event{Actor: actor, ActorID: actorID, FileID: fileID, Data: data}); err != nil {
		return MoveResult{}, err
	}
	return MoveResult{Status: data["status"].(string), IntentSeq: intent.Seq}, nil
}

var fold = cases.Fold()

func nameKey(name string) string { return fold.String(norm.NFC.String(name)) }

// freeName returns the first candidate whose case-folded NFC key is not in the folder (§11).
// A missing folder is empty (dry run). With checkDup, a taken candidate that holds a regular
// file with the hash fileID means the document is already there: dup (§11, duplicate flow).
func freeName(dir string, candidates []string, tried map[string]bool, checkDup bool, fileID string) (name string, ok, dup bool) {
	taken := map[string]string{} // key → entry name
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			taken[nameKey(e.Name())] = e.Name()
		}
	}
	for _, c := range candidates {
		k := nameKey(c)
		if tried[k] {
			continue
		}
		existing, isTaken := taken[k]
		if !isTaken {
			return c, true, false
		}
		if checkDup && sameContent(filepath.Join(dir, existing), fileID) {
			return "", false, true
		}
	}
	return "", false, false
}

// sameContent reports whether path is a regular file whose SHA-256 is fileID.
func sameContent(path, fileID string) bool {
	info, err := fsx.Lstat(path)
	if err != nil || !info.Regular() {
		return false
	}
	sum, err := FileSHA256(path)
	return err == nil && sum == fileID
}

// Precheck returns why a move of op in mode may not happen now ("" = go), §12.3 step 1: halted
// or kill switch, the rate limit (real moves of rate-limited ops), free disk, volume and marker.
// The pipeline asks before it processes a file, so a file that cannot move now is deferred
// without a new decision each scan.
func (x *Executor) Precheck(op, mode string) string {
	if r := x.Gate(); r != "" {
		return r
	}
	if rateLimited[op] && mode != "dry_run" && !x.Rate.Allow(x.Clock.Now()) {
		return ReasonRateLimited
	}
	free, ferr := x.FreeMB()
	if ferr == nil && free < x.MinFreeMB {
		return ReasonDiskLow
	}
	// free space that cannot be read means a missing volume, not a full disk (C101)
	if err := x.CheckVolume(); err != nil || ferr != nil {
		return ReasonArchiveUnavailable
	}
	return ""
}

// FileSHA256 hashes a file (file_id, §1.3).
func FileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// RateLimiter is the sliding 60-minute window of §12.4.
type RateLimiter struct {
	max   int
	times []time.Time
}

// NewRateLimiter allows max moves per hour.
func NewRateLimiter(max int) *RateLimiter { return &RateLimiter{max: max} }

// Seed loads the times of recent moves (from the index at start, §12.4), in any order.
func (r *RateLimiter) Seed(times []time.Time) {
	r.times = append(r.times, times...)
	sort.Slice(r.times, func(i, j int) bool { return r.times[i].Before(r.times[j]) })
}

func (r *RateLimiter) prune(now time.Time) {
	cut := 0
	for cut < len(r.times) && now.Sub(r.times[cut]) >= time.Hour {
		cut++
	}
	r.times = r.times[cut:]
}

// Allow reports whether another move fits into the last hour.
func (r *RateLimiter) Allow(now time.Time) bool {
	r.prune(now)
	return len(r.times) < r.max
}

// Record counts a move.
func (r *RateLimiter) Record(now time.Time) { r.times = append(r.times, now) }

// Names returns the candidate names for collisions: name, name_2 … name_99 (§11). render
// builds the file name for a suffix.
func Names(render func(suffix string) (string, error)) ([]string, error) {
	var out []string
	for i := 1; i <= 99; i++ {
		suffix := ""
		if i > 1 {
			suffix = fmt.Sprintf("_%d", i)
		}
		n, err := render(suffix)
		if err != nil && len(out) > 0 {
			break // a long name has no room for _10 and above
		}
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}
