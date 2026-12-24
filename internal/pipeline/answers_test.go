package pipeline

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/llm"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// What the daemon answers and shows when something is not possible: the user has to learn what to do.

func TestMoveAnswers(t *testing.T) {
	for _, c := range []struct {
		status, reason, code, text string
	}{
		{executor.StatusOK, "", "", ""},
		{"", "", control.CodeHalted, "halted"},
		{executor.StatusDeferred, executor.ReasonHalted, control.CodeHalted, "halted"},
		{executor.StatusDeferred, executor.ReasonKillSwitch, control.CodeKillSwitch, "kill switch"},
		{executor.StatusDeferred, "rate_limited", control.CodeConflict, "cannot move now: rate_limited"},
		{executor.StatusRejected, "identity", control.CodeConflict, "the move failed"},
		{executor.StatusDuplicate, "", control.CodeConflict, "identical file"},
		{executor.StatusFailed, "io", control.CodeConflict, "the move failed"},
		{executor.StatusFailed, executor.ReasonNameExhausted, "fields", "name: all names up to _99 are taken in that folder"},
	} {
		err := moveErr(executor.MoveResult{Status: c.status, Reason: c.reason})
		if codeOf(err) != c.code || err != nil && !strings.Contains(err.Error(), c.text) {
			t.Errorf("%s %s: %v", c.status, c.reason, err)
		}
	}
	if err := moveErr(executor.MoveResult{Status: executor.StatusRejected, Reason: executor.ReasonNotWanted}); !errors.Is(err, ErrTargetChanged) {
		t.Errorf("another target: %v", err)
	}
}

func TestErrorsInWords(t *testing.T) {
	fields := FieldErrors{"name": "too long", "date": "missing"}
	if s := fields.Error(); s != "invalid values: date: missing; name: too long" {
		t.Error(s)
	}
	if r, err := wrapField(ResolveResult{Target: "x"}, nil); err != nil || r.(ResolveResult).Target != "x" {
		t.Errorf("%v %v", r, err)
	}
	if r, err := wrapField(ResolveResult{}, fields); code(err) != control.CodeBadRequest || r != nil {
		t.Errorf("%v %v", r, err)
	}
	refused := &CheckError{Failed: []CheckResult{{ID: "S4", Title: "marker", Detail: "missing"}, {ID: "S8", Title: "tools", Detail: "no git"}}}
	if s := refused.Error(); !strings.HasSuffix(s, "(run tidysafe doctor):\n  S4 marker: missing\n  S8 tools: no git") {
		t.Error(s)
	}
	for in, want := range map[string]string{"": "unknown", "abc": "abc", "0123456789abcdef": "0123456789ab"} {
		if got := shortDigest(in); got != want {
			t.Errorf("digest %q: %q", in, got)
		}
	}
	// The codes of the journal hold no path (I13).
	for err, want := range map[error]string{
		nil: "", llm.ErrDigest: "digest_mismatch", llm.ErrCloudModel: "cloud_model", llm.ErrUnavailable: "unreachable", ErrEgressOpen: "open",
		ErrLLMNotIsolated: "other_user", ErrArchiveMissing: "missing", fsx.ErrMarker: "marker_mismatch", fsx.ErrVolume: "volume_mismatch",
		context.DeadlineExceeded: "timeout", errors.New("/Volumes/x: broken"): "error",
	} {
		if err != nil {
			err = fmt.Errorf("probe: %w", err)
		}
		if got := healthCode(err); got != want {
			t.Errorf("%v: %q, want %q", err, got, want)
		}
	}
}

func TestSameSender(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"Muster", "Muster Energie AG", true}, {"Muster Energie AG", "muster", true}, {"Muster AG", "Muster GmbH", true},
		{"Muster", "Mustermann", false}, {"Bank", "Andere Bankgesellschaft", false}, {"", "Muster", false}, {"Muster", "", false},
	} {
		if SameSender(c.a, c.b) != c.same {
			t.Errorf("%q and %q: %v", c.a, c.b, !c.same)
		}
	}
	for _, c := range []struct {
		hay, needle string
		want        bool
	}{
		{"xmuster muster", "muster", true}, {"émuster", "muster", false}, {"éé, muster.", "muster", true}, {"muster", "", false}, {"éxéx é", "é", true},
	} {
		if containsWord(c.hay, c.needle) != c.want {
			t.Errorf("%q in %q: %v", c.needle, c.hay, !c.want)
		}
	}
	errs := FieldErrors{}
	if checkIssuer("...", errs); errs["issuer"] != "needs at least one letter or digit" {
		t.Errorf("issuer without a letter: %v", errs)
	}
}

// TestStateFiles: a halt that cannot be read is still a halt or refuses the start, and a file that cannot
// be written leaves nothing behind (I9).
func TestStateFiles(t *testing.T) {
	requireUnix(t)
	if os.Getuid() == 0 {
		t.Skip("root may do everything")
	}
	dir := t.TempDir()
	halt := filepath.Join(dir, HaltFile)
	if h, err := readHalt(dir); h != nil || err != nil {
		t.Errorf("no file: %v %v", h, err)
	}
	must(t, removeHalt(dir))
	for _, damaged := range []string{"", "{", "{}", `{"reason": 1}`} {
		os.WriteFile(halt, []byte(damaged), 0o600)
		if h, err := readHalt(dir); err != nil || h == nil || h.Reason != "unknown" {
			t.Errorf("%q: %+v %v", damaged, h, err)
		}
	}
	must(t, writeHalt(dir, HaltState{Reason: "first", Seq: 7}))
	os.Chmod(halt, 0)
	if h, err := readHalt(dir); h != nil || !errors.Is(err, os.ErrPermission) {
		t.Errorf("unreadable: %v %v", h, err)
	}
	os.Chmod(halt, 0o600)
	os.Chmod(dir, 0o500)
	if err := writeHalt(dir, HaltState{Reason: "second"}); !errors.Is(err, os.ErrPermission) {
		t.Errorf("written: %v", err)
	}
	if err := removeHalt(dir); !errors.Is(err, os.ErrPermission) {
		t.Errorf("removed: %v", err)
	}
	if err := cleanTmp(dir); !errors.Is(err, os.ErrPermission) {
		t.Errorf("tmp cannot be made: %v", err)
	}
	os.Chmod(dir, 0o700)
	if h, err := readHalt(dir); err != nil || h.Reason != "first" || h.Seq != 7 {
		t.Errorf("the halt changed: %+v %v", h, err)
	}
	os.Mkdir(filepath.Join(dir, "folder"), 0o700)
	if err := writeAtomic(filepath.Join(dir, "folder"), nil); err == nil {
		t.Error("a folder was replaced")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".tmp-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	if err := syncDir(filepath.Join(dir, "none")); err == nil {
		t.Error("a missing folder was synced")
	}
	locked := filepath.Join(dir, "tmp", "job")
	os.MkdirAll(locked, 0o700)
	os.WriteFile(filepath.Join(locked, "copy"), nil, 0o600)
	os.Chmod(locked, 0o500)
	defer os.Chmod(locked, 0o700)
	if err := cleanTmp(dir); err == nil {
		t.Error("a working copy that cannot be removed is not reported")
	}
}

// tryStart starts the daemon without the checks and gives it up again.
func (e *env) tryStart() error {
	e.t.Helper()
	loaded, err := config.Load(e.policy)
	must(e.t, err)
	d, err := Start(Options{PolicyPath: e.policy, Loaded: loaded, Clock: e.clk, Prober: e.prober, NoSocket: true, NoHealthLoop: true, SkipChecks: true})
	if err == nil {
		d.closeStores()
	}
	return err
}

// TestStartRefuses: what the daemon needs and cannot read refuses the start, and nothing is left open:
// once it is repaired, the daemon starts.
func TestStartRefuses(t *testing.T) {
	if _, err := Start(Options{}); err == nil {
		t.Error("started without a policy")
	}
	e := newEnv(t)
	must(t, e.tryStart())
	state := filepath.Join(e.root, "state")
	audit, _ := filepath.Glob(filepath.Join(state, "audit", "*.jsonl"))
	if len(audit) != 1 {
		t.Fatalf("journal: %v", audit)
	}
	os.WriteFile(filepath.Join(state, HaltFile), []byte(`{"reason":"test"}`), 0o600)
	for _, path := range []string{filepath.Join(state, "sender.key"), audit[0], filepath.Join(state, "tidysafe.db"),
		filepath.Join(state, HaltFile), filepath.Join(e.root, "rules", RulesFile), filepath.Join(state, "tmp")} {
		fi, err := os.Stat(path)
		must(t, err)
		os.Chmod(path, 0)
		if err := e.tryStart(); !errors.Is(err, os.ErrPermission) && !strings.Contains(fmt.Sprint(err), "sender.key") && !strings.Contains(fmt.Sprint(err), "index") {
			t.Errorf("%s cannot be read: %v", filepath.Base(path), err)
		}
		os.Chmod(path, fi.Mode().Perm())
		if err := e.tryStart(); err != nil {
			t.Errorf("%s can be read again: %v", filepath.Base(path), err)
		}
	}
	// A record that was only written by half is cut off and kept (§15.4).
	f, err := os.OpenFile(audit[0], os.O_WRONLY|os.O_APPEND, 0)
	must(t, err)
	f.WriteString(`{"seq":`)
	f.Close()
	must(t, e.tryStart())
	if e.count("journal_repaired", nil) != 1 {
		t.Error("the repair is not in the journal")
	}
}

func TestDefaultProber(t *testing.T) {
	e := newEnv(t)
	loaded, err := config.Load(e.policy)
	must(t, err)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	p := loaded.Policy
	p.Classification.LLM.Endpoint = "http://" + l.Addr().String()
	l.Close() // nobody listens there now
	prober, ctx := NewProber(p), context.Background()
	if _, err := prober.LLM(ctx); !errors.Is(err, llm.ErrUnavailable) {
		t.Errorf("no model server: %v", err)
	}
	if err := prober.Archive(); err != nil {
		t.Errorf("archive: %v", err)
	}
	free, err := prober.DiskFreeMB()
	if v, _ := fsx.VolumeOf(e.root); err != nil || free == 0 || free > 2*v.FreeMB {
		t.Errorf("free: %d MB, the volume says %d: %v", free, v.FreeMB, err)
	}
	for _, endpoint := range []string{"http://127.0.0.1", "http://127.0.0.1:x\x00"} {
		p.Classification.LLM.Endpoint = endpoint
		if err := prober.LLMUser(); err == nil || errors.Is(err, ErrLLMNotIsolated) {
			t.Errorf("endpoint %q: %v", endpoint, err)
		}
	}
	p.Classification.LLM.Provider = "cloud"
	if _, err := prober.LLM(ctx); err == nil {
		t.Error("an unknown provider")
	}
	os.WriteFile(filepath.Join(p.Paths.ArchiveRoot, fsx.MarkerName), []byte("another archive"), 0o640)
	if err := prober.Archive(); !errors.Is(err, fsx.ErrMarker) {
		t.Errorf("another archive: %v", err)
	}
	os.Rename(p.Paths.ArchiveRoot, p.Paths.ArchiveRoot+"-away")
	if err := prober.Archive(); !errors.Is(err, ErrArchiveMissing) {
		t.Errorf("no archive: %v", err)
	}
	if free, err := prober.DiskFreeMB(); err == nil || free != 0 {
		t.Errorf("free space of a missing archive: %d %v", free, err)
	}
}

func TestMoreChecksFail(t *testing.T) {
	e := newEnv(t)
	tool, rules := filepath.Join(e.root, "tools", "sips"), filepath.Join(e.root, "rules", RulesFile)
	expect := func(id, detail string) {
		t.Helper()
		if r := e.checks(true)[id]; r.Status == CheckOK || !strings.Contains(r.Detail, detail) {
			t.Errorf("%s: %+v, want %q", id, r, detail)
		}
	}
	os.Chmod(tool, 0o444)
	expect("S8", "is not executable")
	os.Remove(tool)
	os.Mkdir(tool, 0o755)
	expect("S8", "is not a regular file")
	os.Chmod(rules, 0)
	expect("S12", "permission denied")
	os.Remove(rules)
	os.Mkdir(rules, 0o755)
	expect("S12", "is not a regular file")

	e2 := newEnv(t)
	loaded, err := config.Load(e2.policy)
	must(t, err)
	loaded.Policy.Classification.LLM.ModelDigest = "pinned"
	if r := e2.checksFor(loaded, true)["S11"]; r.Status != CheckWarn || !strings.Contains(r.Detail, "does not match the pin") {
		t.Errorf("another model: %+v", r)
	}
	e2.start().stop()
	if r := e2.checks(true)["S7"]; r.Status != CheckOK || !strings.HasPrefix(r.Detail, "journal seq ") {
		t.Errorf("journal and index: %+v", r)
	}
	os.Remove(filepath.Join(e2.root, "state", "tidysafe.db"))
	if r := e2.checks(true)["S7"]; r.Status != CheckOK || !strings.HasPrefix(r.Detail, "no index yet") {
		t.Errorf("no index: %+v", r)
	}
}

// TestCommandAnswers: a command that is incomplete or not possible does nothing and says so.
func TestCommandAnswers(t *testing.T) {
	e := newEnv(t)
	d := e.start(func(o *Options) { o.SkipChecks = true })
	ctx := context.Background()
	before := len(e.events())
	for _, c := range []struct {
		name string
		args any
		code string
	}{
		{"undo", nil, control.CodeBadRequest},
		{"undo", &control.UndoArgs{Target: "999999"}, control.CodeNotFound},
		{"undo", &control.UndoArgs{Target: strings.Repeat("a", 64)}, control.CodeNotFound},
		{"retry", nil, control.CodeBadRequest},
		{"resolve", nil, control.CodeBadRequest},
		{"resolve", &control.ResolveArgs{ReviewID: "rv-000001", Action: ActionFile, Values: []byte(`{"folder": "x"}`)}, control.CodeBadRequest},
		{"resolve", &control.ResolveArgs{ReviewID: "rv-000001", Action: ActionFile, Values: []byte(`{"date": "x"}`)}, control.CodeNotFound},
		{"rules_save", nil, control.CodeBadRequest},
		{"ingest_result", nil, control.CodeBadRequest},
	} {
		if _, err := d.Handle(ctx, control.Command{Name: c.name, Args: c.args, Peer: control.Peer{UID: 501}}); code(err) != c.code {
			t.Errorf("%s %+v: %v, want %s", c.name, c.args, err, c.code)
		}
	}
	if st, err := d.cmd(t, "resume"); err != nil || st["halted"] != false {
		t.Errorf("resume without a halt: %v %v", st, err)
	}
	if err := d.MarkSeen(ctx, 1<<40, "pc:TEST"); code(err) != control.CodeBadRequest {
		t.Errorf("seen: %v", err)
	}
	if err := d.TrashItem(ctx, "rv-000009", true, 1, "pc:TEST"); code(err) != control.CodeNotFound {
		t.Errorf("back to the inbox: %v", err)
	}
	if _, err := d.RestoreFile(ctx, strings.Repeat("a", 64), 1, "pc:TEST"); code(err) != control.CodeNotFound {
		t.Errorf("restore: %v", err)
	}
	if _, err := d.EmptyTrash(ctx, 1<<40, "pc:TEST"); code(err) != control.CodeConflict { // dry run (I8)
		t.Errorf("empty the trash in dry run: %v", err)
	}
	d.do(func() {
		if err := d.ingestDiscarded(&control.IngestDiscardedArgs{DonePath: "2026-12/x.pdf", Status: "ok"}, control.Peer{}); code(err) != control.CodeNotFound {
			t.Errorf("an upload nobody knows: %v", err)
		}
	})
	if after := len(e.events()); after != before {
		t.Errorf("%d events were journaled", after-before)
	}
	d.do(func() { d.halt("test", "") })
	if _, err := d.EmptyTrash(ctx, 1<<40, "pc:TEST"); code(err) != control.CodeHalted {
		t.Errorf("empty the trash while halted: %v", err)
	}
	busy, release := make(chan struct{}), make(chan struct{})
	go d.do(func() { close(busy); <-release })
	<-busy
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := d.EmptyTrash(gone, 1, "pc:TEST"); !errors.Is(err, context.Canceled) {
		t.Errorf("the window was closed: %v", err)
	}
	close(release)
}

// TestReindexFails: the old index stays in use for reading, the daemon halts, and a reindex later repairs it.
func TestReindexFails(t *testing.T) {
	e := newEnv(t)
	d := e.start(func(o *Options) { o.SkipChecks = true })
	state := filepath.Join(e.root, "state")
	os.Chmod(state, 0o500)
	_, err := d.cmd(t, "reindex")
	os.Chmod(state, 0o700)
	if err == nil || d.haltReason() != HaltIndexFailure {
		t.Fatalf("%v, halted %q", err, d.haltReason())
	}
	if _, err := d.cmd(t, "reindex"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.cmd(t, "resume"); err != nil {
		t.Fatal(err)
	}
	if st, _ := d.cmd(t, "status"); st["index_ok"] != true || st["halted"] != nil {
		t.Errorf("status: %v", st)
	}
	d.do(func() { d.journalBroken = true })
	if _, err := d.cmd(t, "reindex"); code(err) != control.CodeConflict {
		t.Errorf("without a journal: %v", err)
	}
	d.do(func() { d.journalBroken = false })
}

// TestCountRange: what the window tells about the time since the last visit (§19.1).
func TestCountRange(t *testing.T) {
	e := newEnv(t)
	d := e.start(func(o *Options) { o.SkipChecks = true })
	id := func(n int) string { return fmt.Sprintf("%064x", n) }
	tail := func() (seq int64) {
		d.do(func() { seq, _ = d.j.Tail() })
		return seq
	}
	document := func(n int, method, op, status, decision string) {
		d.put("file_detected", id(n), map[string]any{"original_name": "a.pdf", "type": "pdf"})
		d.put("classification", id(n), map[string]any{"method": method, "category": "rechnung", "issuer": "Muster"})
		d.put("decision", id(n), map[string]any{"decision": decision})
		if op != "" {
			d.put("action_result", id(n), map[string]any{"op": op, "status": status,
				"dst": map[string]any{"root": "archive_root", "path": fmt.Sprintf("%d.pdf", n)}})
		}
	}
	d.do(func() { document(90, "rule", "file", "ok", "file") }) // before the range
	from := tail()
	d.do(func() {
		document(1, "rule", "file", "ok", "file")
		document(2, "rule", "file", "recovered_ok", "file")
		document(3, "llm", "file", "ok", "file")
		document(4, "archive", "file", "ok", "file")
		document(5, "rule", "resolve", "ok", "review")
		document(6, "rule", "file", "failed", "review")
		document(7, "rule", "", "", "review")
		d.put("decision", id(7), map[string]any{"decision": "file"}) // the last one counts
		d.put("review_created", id(5), map[string]any{"review_id": "rv-000001", "reason": "no_date", "virtual": false})
		d.put("review_created", id(6), map[string]any{"review_id": "rv-000002", "reason": "no_date", "virtual": true})
		d.put("rule_created", "", map[string]any{"rule_id": "r-0009"})
		d.put("ingest_result", "", map[string]any{"status": "ok", "name": "a.pdf"})
		d.put("ingest_result", "", map[string]any{"status": "failed", "name": "b.pdf"})
		d.put("error", "", map[string]any{"reason": "x"})
	})
	to := tail()
	d.do(func() { document(91, "rule", "file", "ok", "file") }) // after the range
	count := func(mode string, after, to int64) (c RangeCounts) {
		d.do(func() {
			var err error
			if c, err = CountRange(d.ix.DB(), mode, after, to); err != nil {
				t.Error(err)
			}
		})
		return c
	}
	live := RangeCounts{FiledRule: 2, FiledLLM: 1, FiledArchive: 1, FiledUser: 1, Review: 1, Ingested: 1, RulesCreated: 1, Errors: 3}
	if got := count(config.ModeLive, from, to); got != live {
		t.Errorf("live: %+v\nwant  %+v", got, live)
	}
	dry := live
	dry.FiledRule, dry.FiledUser, dry.Review = 3, 0, 2
	if got := count(config.ModeDryRun, from, to); got != dry {
		t.Errorf("dry run: %+v\nwant     %+v", got, dry)
	}
	if got := count(config.ModeLive, to, to); got != (RangeCounts{}) {
		t.Errorf("nothing new: %+v", got)
	}
}

// TestUsualPayments: a method is proposed only if the latest three invoices of the sender agree (C44).
func TestUsualPayments(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("payments: {}", "payments: {Hausbank: bank, Karte-Anna: card}")
	e.setPolicy(`  document:  "{date}_{issuer}_{label}"`, "  document:  \"{date}_{issuer}_{label}\"\n  paid: \"{sender}_{date}_{payment}\"")
	e.setPolicy("    dir: \"Rechnungen/{year}\"\n    template: document", "    dir: \"Rechnungen/{year}\"\n    template: paid")
	e.writePolicy(e.src)
	d := e.start(func(o *Options) { o.SkipChecks = true })
	n := 0
	invoices := func(category, issuer string, payments ...string) {
		for _, p := range payments { // the oldest first
			n++
			if _, err := d.ix.DB().Exec(`INSERT INTO files(file_id, first_seen, original_name, status, root, rel_path, category, issuer, doc_date, method, payment, last_seq)
				VALUES (?, '', 'a.pdf', 'archived', 'archive_root', ?, ?, ?, ?, 'user', ?, 1)`, fmt.Sprintf("%064x", n), fmt.Sprintf("%d.pdf", n), category, issuer, fmt.Sprintf("2026-01-%02d", n), p); err != nil {
				t.Fatal(err)
			}
		}
	}
	d.do(func() {
		invoices("rechnung", "Laden", "Karte-Anna", "Hausbank", "Hausbank", "Hausbank")
		invoices("rechnung", "Wechselnd", "Hausbank", "Karte-Anna", "Hausbank")
		invoices("rechnung", "Zwei", "Hausbank", "Hausbank")
		invoices("rechnung", "Alt", "Postkonto", "Postkonto", "Postkonto") // not in the policy any more
		invoices("steuern", "Amt", "Hausbank", "Hausbank", "Hausbank")
		got, err := UsualPayments(d.ix.DB(), d.cfg.Policy)
		if err != nil || len(got) != 1 || got[FoldIssuer("LADEN")] != "Hausbank" {
			t.Errorf("%v %v", got, err)
		}
	})
}

// TestRuleRefused: a rule is written as a whole or not at all, and the user learns why.
func TestRuleRefused(t *testing.T) {
	e := newEnv(t)
	e.realRulesRepo(t)
	e.setPolicy("mode: dry_run", "mode: supervised")
	d := e.startProcessing(t)
	ctx := context.Background()
	e.inbox("scan.pdf", docgen.TextPDF(invoiceText))
	d.settle(t, e)
	id := d.items(t)[0].id
	repo := filepath.Join(e.root, "rules")
	path := filepath.Join(repo, RulesFile)
	old, _ := os.ReadFile(path)
	in := RuleInput{Category: "rechnung", Issuer: "Muster-Neu", Phrases: []string{"Musterwerk Energie"}, Priority: 7}
	refused := func(what string, in RuleInput, text string) {
		t.Helper()
		if _, err := d.CreateRule(ctx, id, in, true, "ui:admin"); code(err) != control.CodeConflict || !strings.Contains(err.Error(), text) {
			t.Errorf("%s: %v", what, err)
		}
	}
	later, same := in, in
	later.Priority, same.Priority = 200, 100
	refused("another rule goes first", later, "the rule r-0001 goes first")
	refused("the same priority", same, "another rule with the same priority")

	os.Chmod(repo, 0o500)
	refused("read-only", in, "could not be written")
	_, err := d.Handle(ctx, control.Command{Name: "rules_save", Args: &control.RulesSaveArgs{Text: string(old) + "# x\n", Version: rulesVersion(old)}, Peer: control.Peer{UID: 501}})
	if code(err) != control.CodeConflict || !strings.Contains(err.Error(), "could not be written") {
		t.Errorf("edited rules: %v", err)
	}
	os.Chmod(repo, 0o750)
	if now, _ := os.ReadFile(path); string(now) != string(old) || e.count("rule_created", nil)+e.count("rules_edited", nil) != 0 {
		t.Error("the rules changed")
	}
	os.WriteFile(path, []byte("version: 7\n"), 0o640)
	refused("faulty rules", in, "not valid at the moment")
	os.WriteFile(path, []byte("rules:\n"+strings.SplitN(string(old), "rules:\n", 2)[1]+"version: 1\n"), 0o640)
	refused("the list is not at the end", in, "cannot be extended automatically")
	os.Remove(path)
	if _, err := d.CreateRule(ctx, id, in, true, "ui:admin"); err == nil {
		t.Error("created without a rules file")
	}
	if _, err := d.cmd(t, "rules_read"); code(err) != control.CodeInternal {
		t.Errorf("rules_read: %v", err)
	}
	os.WriteFile(path, old, 0o640)

	// The rule is in force although it could not be committed; the window says so until it works again.
	conf := filepath.Join(repo, ".git", "config")
	clean, _ := os.ReadFile(conf)
	os.WriteFile(conf, append(clean[:len(clean):len(clean)], "[remote \"origin\"]\n\turl = https://example.org/r.git\n"...), 0o640)
	if _, err := d.CreateRule(ctx, id, in, true, "ui:admin"); err != nil {
		t.Fatal(err)
	}
	if st, _ := d.cmd(t, "status"); attentionKinds(st) != "rules_repo_has_remote" {
		t.Errorf("attention: %v", st["attention"])
	}
	os.WriteFile(conf, clean, 0o640)
	in.Priority = 6
	if _, err := d.CreateRule(ctx, id, in, true, "ui:admin"); err != nil {
		t.Fatal(err)
	}
	if st, _ := d.cmd(t, "status"); attentionKinds(st) != "" {
		t.Errorf("attention: %v", st["attention"])
	}
	// Without the text of the document there is nothing a rule could recognize.
	os.RemoveAll(filepath.Join(e.root, "state", "cache"))
	refused("no text", in, "has no text")
}

// TestAnchor: the number and hash the user notes down (§20.5).
func TestAnchor(t *testing.T) {
	e := newEnv(t)
	d := e.start(func(o *Options) { o.SkipChecks = true })
	recs := e.events()
	last := recs[len(recs)-1]
	for _, seq := range []int64{0, last.Seq} {
		if n, hash, ts, err := d.AnchorAt(seq); err != nil || n != last.Seq || hash != last.Hash || ts != last.TS {
			t.Errorf("%d: %d %s %s %v", seq, n, hash, ts, err)
		}
	}
	if _, _, _, err := d.AnchorAt(last.Seq + 1000); !errors.Is(err, ErrNoRecord) {
		t.Errorf("no such record: %v", err)
	}
	audit, _ := filepath.Glob(filepath.Join(e.root, "state", "audit", "*.jsonl"))
	os.Chmod(audit[0], 0)
	defer os.Chmod(audit[0], 0o600)
	if _, _, _, err := d.AnchorAt(1); err == nil || errors.Is(err, ErrNoRecord) {
		t.Errorf("unreadable journal: %v", err)
	}
}
