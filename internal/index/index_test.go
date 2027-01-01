package index

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/journal"
)

var t0 = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

// fid returns a deterministic file_id (64 hex chars).
func fid(n int) string { return fmt.Sprintf("%064x", n) }

// chain builds hash-chained records in memory (journal.NewRecord), one second apart.
type chain struct {
	t    *testing.T
	recs []journal.Record
}

func (c *chain) add(event, actor, fileID string, data map[string]any) journal.Record {
	c.t.Helper()
	prev, seq := "", int64(len(c.recs)+1)
	if len(c.recs) > 0 {
		prev = c.recs[len(c.recs)-1].Hash
	}
	actorID := ""
	if actor == journal.ActorUser {
		actorID = "ui:admin"
	}
	var payload any // a nil map would marshal as null, not as an object
	if data != nil {
		payload = data
	}
	r, err := journal.NewRecord(journal.Event{Event: event, Actor: actor, ActorID: actorID, FileID: fileID, Data: payload},
		seq, t0.Add(time.Duration(seq)*time.Second), prev)
	if err != nil {
		c.t.Fatal(err)
	}
	c.recs = append(c.recs, r)
	return r
}

func (c *chain) d(event, fileID string, data map[string]any) journal.Record {
	return c.add(event, journal.ActorDaemon, fileID, data)
}

func openT(t *testing.T) *Index {
	t.Helper()
	ix, err := Open(filepath.Join(t.TempDir(), "tidysafe.db"), withSynchronousOff())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ix.Close() })
	return ix
}

func applyAll(t *testing.T, ix *Index, recs []journal.Record) {
	t.Helper()
	for _, r := range recs {
		if err := ix.Apply(r); err != nil {
			t.Fatalf("apply seq %d %s: %v", r.Seq, r.Event, err)
		}
	}
}

func q1(t *testing.T, ix *Index, query string, args ...any) string {
	t.Helper()
	var v sql.NullString
	err := ix.db.QueryRow(query, args...).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "<none>"
	}
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	if !v.Valid {
		return "<null>"
	}
	return v.String
}

func TestSchemaAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tidysafe.db")
	ix, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"meta", "files", "events", "review_items", "attention", "sender_keys",
		"rule_hits", "approvals", "dryrun_memo", "stats_daily", "trash", "upload_discard", "schema_migrations"} {
		if q1(t, ix, `SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table) != table {
			t.Errorf("table %s missing", table)
		}
	}
	if got := q1(t, ix, `PRAGMA journal_mode`); got != "wal" {
		t.Errorf("journal_mode = %s, want wal (§16.1)", got)
	}
	if got := q1(t, ix, `PRAGMA synchronous`); got != "2" {
		t.Errorf("synchronous = %s, want 2 (FULL, §16.1)", got)
	}
	if got := q1(t, ix, `PRAGMA foreign_keys`); got != "1" {
		t.Errorf("foreign_keys = %s", got)
	}
	ix.db.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (99, 'x')`)
	ix.Close()
	if _, err := Open(path); !errors.Is(err, ErrSchema) {
		t.Errorf("newer schema: %v, want ErrSchema", err)
	}
}

func TestReadOnlyPool(t *testing.T) {
	name := "with space#and%odd?chars.db" // URI special characters must be escaped (uriPath)
	if runtime.GOOS == "windows" {
		name = strings.ReplaceAll(name, "?", "") // not allowed in Windows file names
	}
	path := filepath.Join(t.TempDir(), name)
	ix, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ix.Close()
	c := &chain{t: t}
	applyAll(t, ix, []journal.Record{c.d("daemon_started", "", map[string]any{"pid": 1})})
	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	var n int
	if err := ro.QueryRow(`SELECT COUNT(*) FROM events`).Scan(&n); err != nil || n != 1 {
		t.Errorf("read-only count = %d, %v", n, err)
	}
	if _, err := ro.Exec(`DELETE FROM events`); err == nil {
		t.Error("read-only pool accepted a write")
	}
}

func TestApplyOrder(t *testing.T) {
	ix := openT(t)
	c := &chain{t: t}
	r1 := c.d("daemon_started", "", nil)
	r2 := c.d("run_started", "", map[string]any{"trigger": "timer"})
	if err := ix.Apply(r2); !errors.Is(err, ErrOutOfOrder) {
		t.Errorf("gap: %v", err)
	}
	applyAll(t, ix, []journal.Record{r1})
	if err := ix.Apply(r1); !errors.Is(err, ErrOutOfOrder) {
		t.Errorf("duplicate: %v", err)
	}
	bad := r2
	bad.PrevHash = strings.Repeat("1", 64)
	if err := ix.Apply(bad); !errors.Is(err, ErrOutOfOrder) {
		t.Errorf("wrong prev_hash: %v", err)
	}
	applyAll(t, ix, []journal.Record{r2})
	seq, hash, err := ix.Tail()
	if err != nil || seq != 2 || hash != r2.Hash {
		t.Errorf("tail = %d %s %v", seq, hash, err)
	}
}

func TestFailedProjectionRollsBack(t *testing.T) {
	ix := openT(t)
	c := &chain{t: t}
	applyAll(t, ix, []journal.Record{c.d("file_detected", fid(1), map[string]any{"original_name": "a.pdf", "size": 1, "type": "pdf"})})
	bad := c.d("action_result", fid(1), map[string]any{"op": "teleport", "status": "ok", "dst": map[string]any{"root": "x", "path": "y"}})
	if err := ix.Apply(bad); err == nil {
		t.Fatal("unknown op accepted")
	}
	if seq, _, _ := ix.Tail(); seq != 1 {
		t.Errorf("tail moved to %d after a failed projection", seq)
	}
	if n := q1(t, ix, `SELECT COUNT(*) FROM events`); n != "1" {
		t.Errorf("events = %s, want 1 (rolled back)", n)
	}
}

// TestImportProjection: archive_added, the import, copies and duplicates (§10.8 Existing archive,
// §16.3).
func TestImportProjection(t *testing.T) {
	ix := openT(t)
	c := &chain{t: t}
	a := fid(7)
	at := func(root, path string) map[string]any { return map[string]any{"root": root, "path": path} }
	row := func(id string) string {
		return q1(t, ix, `SELECT status||'|'||root||'|'||rel_path||'|'||COALESCE(type,'-')||'|'||COALESCE(method,'-')||'|'||COALESCE(category,'-')||'|'||
			COALESCE(issuer,'-')||'|'||COALESCE(issuer_text,'-')||'|'||COALESCE(doc_date,'-') FROM files WHERE file_id=?`, id)
	}
	refs := func() string {
		return q1(t, ix, `SELECT COALESCE((SELECT value FROM meta WHERE key='refs_version'), '-')`)
	}
	step := func(want string, recs ...journal.Record) {
		t.Helper()
		applyAll(t, ix, recs)
		if got := row(a); got != want {
			t.Errorf("after %s\n got %s\nwant %s", recs[len(recs)-1].Event, got, want)
		}
	}
	// Decided in dry run before the archive was indexed: that does not make it a reference.
	step("archived|archive_root|R/2025/a.pdf|pdf|-|-|-|-|-",
		c.d("file_detected", a, map[string]any{"original_name": "scan.pdf", "type": "pdf"}),
		c.d("classification", a, map[string]any{"method": "rule", "rule_id": "r-0001", "category": "rechnung", "issuer": "X"}),
		c.d("archive_added", a, map[string]any{"to": at("archive_root", "R/2025/a.pdf"), "type": "pdf", "copy_of": nil, "trigger": "index_archive"}))
	if refs() != "-" {
		t.Errorf("refs_version = %s before the import", refs())
	}
	imported := c.d("classification", a, map[string]any{"method": "imported", "rule_id": "", "category": "rechnung", "issuer": "Musterwerk",
		"date": "2025-03-01", "issuer_text": "musterwerk ag"})
	const want = "archived|archive_root|R/2025/a.pdf|pdf|imported|rechnung|Musterwerk|musterwerk ag|2025-03-01"
	step(want, imported)
	if refs() != fmt.Sprint(imported.Seq) {
		t.Errorf("refs_version = %s, want %d", refs(), imported.Seq)
	}
	// An import by the sender's learned scheme keeps the scheme (§12.7).
	imported = c.d("classification", a, map[string]any{"method": "imported", "rule_id": "", "category": "rechnung", "issuer": "Musterwerk",
		"date": "2025-03-01", "issuer_text": "musterwerk ag", "dir_pattern": "R/{year}", "name_pattern": "{date}_{issuer}"})
	step(want, imported)
	if got := q1(t, ix, `SELECT dir_pattern||'|'||name_pattern FROM files WHERE file_id=?`, a); got != "R/{year}|{date}_{issuer}" {
		t.Errorf("imported scheme = %s", got)
	}
	// A copy in the archive and a duplicate from the inbox leave the row alone.
	step(want, c.d("archive_added", a, map[string]any{"to": at("archive_root", "Alt/a.pdf"), "copy_of": at("archive_root", "R/2025/a.pdf"), "trigger": "index_archive"}))
	step(want,
		c.d("file_detected", a, map[string]any{"original_name": "again.pdf", "type": "pdf"}),
		c.d("decision", a, map[string]any{"decision": "duplicate", "reason": "duplicate_of_archive", "mode": "live"}), // C169
		c.d("action_result", a, map[string]any{"op": "to_duplicates", "status": "ok", "dst": at("duplicates", "a_again.pdf")}))
	if refs() != fmt.Sprint(imported.Seq) {
		t.Errorf("refs_version = %s after copies, want %d", refs(), imported.Seq)
	}
	rekey := c.d("extraction_done", a, map[string]any{"rekey": true, "sender_keys": []any{map[string]any{"kind": "iban", "hash": "h2"}}})
	step(want, rekey)
	if refs() != fmt.Sprint(rekey.Seq) {
		t.Errorf("refs_version = %s after a rekey, want %d", refs(), rekey.Seq)
	}
	// Found by the reconciliation: notable; imported on request: not (§19.2).
	applyAll(t, ix, []journal.Record{c.d("archive_added", fid(8), map[string]any{"to": at("archive_root", "b.pdf")})})
	if got := q1(t, ix, `SELECT group_concat(event||':'||notable, ',') FROM (SELECT * FROM events WHERE event='archive_added' ORDER BY seq)`); got != "archive_added:0,archive_added:0,archive_added:1" {
		t.Errorf("notable = %s", got)
	}
}

// TestFileLifecycle follows a file through rule filing, undo, review and resolution (§8.4,
// §10.8, §14.1, §16.3, §19.2).
func TestFileLifecycle(t *testing.T) {
	ix := openT(t)
	c := &chain{t: t}
	f := fid(1)
	c.d("config_loaded", "", map[string]any{"policy_sha256": "p1", "rules_sha256": "r1", "mode": "live", "fingerprint": "fp1"})
	c.d("file_detected", f, map[string]any{"original_name": "scan.pdf", "size": 10, "type": "pdf"})
	c.d("extraction_done", f, map[string]any{"sender_keys": []any{map[string]any{"kind": "iban", "hash": "h1"}}})
	c.d("classification", f, map[string]any{"method": "rule", "rule_id": "r-0001", "category": "rechnung", "issuer": "Musterwerk"})
	c.d("decision", f, map[string]any{"decision": "file", "date": "2026-11-03", "issuer_text": "musterwerk energie ag", "mode": "live"})
	c.d("action_intent", f, map[string]any{"op": "file"})
	filed := c.d("action_result", f, map[string]any{"op": "file", "status": "ok", "dst": map[string]any{"root": "archive_root", "path": "Rechnungen/2026/x.pdf"}})
	applyAll(t, ix, c.recs)

	row := q1(t, ix, `SELECT status||'|'||root||'|'||rel_path||'|'||category||'|'||issuer||'|'||method||'|'||doc_date||'|'||issuer_text||'|'||archived_seq FROM files WHERE file_id=?`, f)
	want := fmt.Sprintf("archived|archive_root|Rechnungen/2026/x.pdf|rechnung|Musterwerk|rule|2026-11-03|musterwerk energie ag|%d", filed.Seq)
	if row != want {
		t.Errorf("files row\n got %s\nwant %s", row, want)
	}
	if got := q1(t, ix, `SELECT value FROM meta WHERE key='refs_version'`); got != fmt.Sprint(filed.Seq) {
		t.Errorf("refs_version = %s, want %d (a rule-filed file is a reference)", got, filed.Seq)
	}
	if got := q1(t, ix, `SELECT hits FROM rule_hits WHERE rule_id='r-0001'`); got != "1" {
		t.Errorf("rule_hits = %s", got)
	}
	if got := q1(t, ix, `SELECT hash FROM sender_keys WHERE file_id=? AND kind='iban'`, f); got != "h1" {
		t.Errorf("sender key = %s", got)
	}
	if got := q1(t, ix, `SELECT group_concat(event, ',') FROM (SELECT event FROM events WHERE notable=1 ORDER BY seq)`); got != "config_loaded,action_result" {
		t.Errorf("notable = %s", got)
	}

	// Undo -> review: the reference leaves the set.
	c2 := len(c.recs)
	c.add("undo", journal.ActorUser, f, map[string]any{"target_seq": filed.Seq, "review_id": "rv-000001", "via": "ui"})
	undone := c.add("action_result", journal.ActorUser, f, map[string]any{"op": "undo", "status": "ok", "dst": map[string]any{"root": "review", "path": "abc_scan.pdf"}})
	c.d("review_created", f, map[string]any{"review_id": "rv-000001", "reason": "undo", "fields": []any{}, "proposal": map[string]any{"method": "llm", "category": "rechnung", "issuer": "Musterwerk"}, "virtual": false})
	c.add("review_resolved", journal.ActorUser, f, map[string]any{"review_id": "rv-000001", "action": "approve",
		"values": map[string]any{"category": "rechnung", "issuer": "Musterwerk"}, "issuer_text": "musterwerk energie ag", "corrected": false, "version": 2})
	resolved := c.add("action_result", journal.ActorUser, f, map[string]any{"op": "resolve", "status": "ok", "dst": map[string]any{"root": "archive_root", "path": "Rechnungen/2026/x.pdf"}})
	applyAll(t, ix, c.recs[c2:])
	_ = undone
	if got := q1(t, ix, `SELECT status||'|'||method||'|'||archived_seq FROM files WHERE file_id=?`, f); got != fmt.Sprintf("archived|user|%d", resolved.Seq) {
		t.Errorf("after resolve: %s", got)
	}
	if got := q1(t, ix, `SELECT status||'|'||version||'|'||resolved_by||'|'||rel_path FROM review_items WHERE id='rv-000001'`); got != "resolved|2|ui:admin|abc_scan.pdf" {
		t.Errorf("review item: %s", got)
	}
	if got := q1(t, ix, `SELECT count FROM approvals WHERE issuer_cf='musterwerk' AND category='rechnung'`); got != "1" {
		t.Errorf("approvals = %s (approving an LLM proposal counts, §14.1)", got)
	}
	if got := q1(t, ix, `SELECT value FROM meta WHERE key='refs_version'`); got != fmt.Sprint(resolved.Seq) {
		t.Errorf("refs_version = %s, want %d", got, resolved.Seq)
	}
}

// A crash between the move and its review_resolved loses the values of the user. What was proposed must
// not be taken for them (C161).
func TestResolveWithoutItsValuesTeachesNothing(t *testing.T) {
	ix := openT(t)
	c := &chain{t: t}
	f := fid(7)
	review := map[string]any{"root": "review", "path": "abc_scan.pdf"}
	c.d("file_detected", f, map[string]any{"original_name": "scan.pdf", "type": "pdf"})
	c.d("classification", f, map[string]any{"method": "rule", "category": "rechnung", "issuer": "Falsch", "rule_id": "r-0001", "dir_pattern": "A", "name_pattern": "B"})
	c.d("decision", f, map[string]any{"decision": "review", "reason": "supervised", "mode": "supervised", "date": "2026-11-20", "issuer_text": "falsch", "payment": "Bank"})
	c.d("action_result", f, map[string]any{"op": "to_review", "status": "ok", "dst": review})
	c.d("review_created", f, map[string]any{"review_id": "rv-000001", "reason": "supervised", "fields": []any{}, "virtual": false})
	c.add("action_result", journal.ActorUser, f, map[string]any{"op": "resolve", "status": "ok", "dst": map[string]any{"root": "archive_root", "path": "Vertraege/x.pdf"}})
	applyAll(t, ix, c.recs)
	const row = `SELECT status||'|'||rel_path||'|'||COALESCE(method,'-')||COALESCE(category,'-')||COALESCE(issuer,'-')||COALESCE(issuer_text,'-')||COALESCE(doc_date,'-')||
		COALESCE(dir_pattern,'-')||COALESCE(name_pattern,'-')||COALESCE(payment,'-') FROM files WHERE file_id=?`
	if got := q1(t, ix, row, f); got != "archived|Vertraege/x.pdf|--------" {
		t.Errorf("after the move: %s", got)
	}
	if got := q1(t, ix, `SELECT value FROM meta WHERE key='refs_version'`); got != "<none>" {
		t.Errorf("refs_version = %s", got)
	}

	n := len(c.recs)
	c.add("review_resolved", journal.ActorUser, f, map[string]any{"review_id": "rv-000001", "action": "file", "corrected": true, "version": 2,
		"values": map[string]any{"category": "vertrag", "issuer": "Richtig", "date": "2026-10-01"}})
	applyAll(t, ix, c.recs[n:])
	if got := q1(t, ix, row, f); got != "archived|Vertraege/x.pdf|uservertragRichtig-2026-10-01---" {
		t.Errorf("after the values: %s", got)
	}
}

func TestLLMAutoFileIsNoReference(t *testing.T) {
	ix := openT(t)
	c := &chain{t: t}
	f := fid(2)
	c.d("file_detected", f, map[string]any{"original_name": "a.pdf", "type": "pdf"})
	c.d("classification", f, map[string]any{"method": "llm", "category": "rechnung", "issuer": "X"})
	c.d("action_result", f, map[string]any{"op": "file", "status": "ok", "dst": map[string]any{"root": "archive_root", "path": "R/a.pdf"}})
	applyAll(t, ix, c.recs)
	if got := q1(t, ix, `SELECT method FROM files WHERE file_id=?`, f); got != "llm_auto" {
		t.Errorf("method = %s, want llm_auto", got)
	}
	if got := q1(t, ix, `SELECT value FROM meta WHERE key='refs_version'`); got != "<none>" {
		t.Errorf("refs_version = %s; llm_auto is not a reference (§10.8)", got)
	}
}

func TestDryRunMemoAndBlocked(t *testing.T) {
	ix := openT(t)
	c := &chain{t: t}
	f := fid(3)
	c.d("config_loaded", "", map[string]any{"policy_sha256": "p", "rules_sha256": "r", "mode": "dry_run", "fingerprint": "fpA"})
	c.d("file_detected", f, map[string]any{"original_name": "a.pdf", "type": "pdf"})
	dec := c.d("decision", f, map[string]any{"decision": "file", "reason": "rule", "mode": "dry_run"})
	c.d("action_result", f, map[string]any{"op": "file", "status": "failed", "error": map[string]any{"code": "blocked"}})
	applyAll(t, ix, c.recs)
	if got := q1(t, ix, `SELECT fingerprint||'|'||refs_version||'|'||seq FROM dryrun_memo WHERE file_id=?`, f); got != fmt.Sprintf("fpA|0|%d", dec.Seq) {
		t.Errorf("memo = %s", got)
	}
	if got := q1(t, ix, `SELECT notable FROM events WHERE seq=?`, dec.Seq); got != "1" {
		t.Errorf("dry-run decision notable = %s (§19.2)", got)
	}
	if got := q1(t, ix, `SELECT status FROM files WHERE file_id=?`, f); got != "blocked" {
		t.Errorf("status = %s, want blocked", got)
	}
	applyAll(t, ix, []journal.Record{c.add("retry", journal.ActorUser, f, nil)})
	if got := q1(t, ix, `SELECT status FROM files WHERE file_id=?`, f); got != "inbox" {
		t.Errorf("after retry: %s", got)
	}
}

func TestArchiveReconciliation(t *testing.T) {
	ix := openT(t)
	c := &chain{t: t}
	a, b := fid(4), fid(5)
	c.d("archive_added", a, map[string]any{"to": map[string]any{"root": "archive_root", "path": "Alt/2025/a.pdf"}, "size": 5})
	moved := c.d("archive_moved", a, map[string]any{"from": map[string]any{"root": "archive_root", "path": "Alt/2025/a.pdf"},
		"to": map[string]any{"root": "archive_root", "path": "Steuern/2025/a.pdf"}, "how": "rename",
		"learned": map[string]any{"category_before": "", "category_after": "steuern", "dir_pattern": "Steuern/{year}", "name_pattern": ""}})
	c.d("archive_added", b, map[string]any{"to": map[string]any{"root": "archive_root", "path": "Alt/2025/a.pdf"}, "size": 6})
	removed := c.d("archive_removed", a, map[string]any{"from": map[string]any{"root": "archive_root", "path": "Steuern/2025/a.pdf"}, "was_reference": true})
	applyAll(t, ix, c.recs)
	if got := q1(t, ix, `SELECT status||'|'||COALESCE(root,'-')||'|'||category||'|'||method||'|'||dir_pattern FROM files WHERE file_id=?`, a); got != "gone|-|steuern|user|Steuern/{year}" {
		t.Errorf("a = %s", got)
	}
	if got := q1(t, ix, `SELECT status||'|'||rel_path||'|'||original_name FROM files WHERE file_id=?`, b); got != "archived|Alt/2025/a.pdf|a.pdf" {
		t.Errorf("b = %s", got)
	}
	if got := q1(t, ix, `SELECT value FROM meta WHERE key='refs_version'`); got != fmt.Sprint(removed.Seq) {
		t.Errorf("refs_version = %s (moved at %d, removed at %d)", got, moved.Seq, removed.Seq)
	}
}

func TestLocationClaimed(t *testing.T) {
	ix := openT(t)
	c := &chain{t: t}
	c.d("file_detected", fid(6), map[string]any{"original_name": "scan.pdf"})
	c.d("file_detected", fid(7), map[string]any{"original_name": "scan.pdf"}) // the first vanished by hand
	applyAll(t, ix, c.recs)
	if got := q1(t, ix, `SELECT COALESCE(root,'-') FROM files WHERE file_id=?`, fid(6)); got != "-" {
		t.Errorf("old row keeps the location: %s", got)
	}
	if got := q1(t, ix, `SELECT rel_path FROM files WHERE file_id=?`, fid(7)); got != "scan.pdf" {
		t.Errorf("new row = %s", got)
	}
}

func TestAttentionSeenStats(t *testing.T) {
	ix := openT(t)
	c := &chain{t: t}
	c.d("attention_changed", "", map[string]any{"kind": "llm_unavailable", "active": true, "severity": "warning", "detail": "timeout"})
	c.d("halted", "", map[string]any{"reason": "journal_failure", "detail": ""})
	c.d("kill_switch", "", map[string]any{"present": true})
	c.add("seen", journal.ActorUser, "", map[string]any{"from_seq": 1, "to_seq": 3})
	c.add("log_seen", journal.ActorUser, "", map[string]any{"to_seq": 2})
	c.d("run_finished", "", map[string]any{"duration_ms": 5, "counts": map[string]any{"filed": 2, "review": 1, "errors": 0}})
	c.add("ingest_result", journal.ActorIngest, "", map[string]any{"status": "ok"})
	c.d("ingest_stopped", "", map[string]any{"reason": "stale"})
	c.d("health", "", map[string]any{"component": "ollama", "ok": true})
	applyAll(t, ix, c.recs)
	if got := q1(t, ix, `SELECT group_concat(kind||':'||severity, ',') FROM (SELECT * FROM attention ORDER BY kind)`); got != "halted:critical,kill_switch:critical,llm_unavailable:warning" {
		t.Errorf("attention = %s", got)
	}
	c2 := len(c.recs)
	c.add("resumed", journal.ActorUser, "", map[string]any{"halted_since": "x"})
	c.d("kill_switch", "", map[string]any{"present": false})
	c.d("attention_changed", "", map[string]any{"kind": "llm_unavailable", "active": false, "severity": "warning"})
	c.d("health", "", map[string]any{"component": "ollama", "ok": false})
	applyAll(t, ix, c.recs[c2:])
	if got := q1(t, ix, `SELECT COUNT(*) FROM attention`); got != "0" {
		t.Errorf("attention left: %s", got)
	}
	if got := q1(t, ix, `SELECT value FROM meta WHERE key='last_seen_seq'`); got != "3" {
		t.Errorf("last_seen_seq = %s", got)
	}
	if got := q1(t, ix, `SELECT value || (SELECT notable FROM events WHERE event = 'log_seen') FROM meta WHERE key='last_seen_log_seq'`); got != "20" {
		t.Errorf("last_seen_log_seq and notable = %s", got)
	}
	if got := q1(t, ix, `SELECT value FROM meta WHERE key='ingest_state'`); got != "stopped:stale" {
		t.Errorf("ingest_state = %s", got)
	}
	if got := q1(t, ix, `SELECT group_concat(key||'='||value, ',') FROM (SELECT * FROM stats_daily ORDER BY key)`); got != "ingested=1,run_filed=2,run_review=1" {
		t.Errorf("stats = %s", got)
	}
	if got := q1(t, ix, `SELECT group_concat(notable, '') FROM (SELECT notable FROM events WHERE event='health' ORDER BY seq)`); got != "01" {
		t.Errorf("health notable = %s (only ok:false, §19.2)", got)
	}
}

// TestBrokenMigrationFails guards the migration error path: a failing statement must abort
// Open and leave no schema_migrations row behind.
func TestBrokenMigrationFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tidysafe.db")
	db, err := sql.Open("sqlite", dsn(path, false, "OFF"))
	if err != nil {
		t.Fatal(err)
	}
	// A table named like one of migration 0001 makes its CREATE TABLE fail.
	if _, err := db.Exec(`CREATE TABLE files (x INTEGER)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, err := Open(path); err == nil {
		t.Fatal("Open succeeded although migration 0001 failed")
	}
	db, _ = sql.Open("sqlite", dsn(path, false, "OFF"))
	defer db.Close()
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n)
	if n != 0 {
		t.Errorf("schema_migrations has %d rows after a failed migration", n)
	}
}

// Trash and restore follow from the result of the move alone (C143).
func TestTrashProjection(t *testing.T) {
	ix := openT(t)
	c := &chain{t: t}
	f := fid(7)
	n := 0
	apply := func() { t.Helper(); applyAll(t, ix, c.recs[n:]); n = len(c.recs) }
	move := func(op, root, path string) {
		c.add("action_result", journal.ActorUser, f, map[string]any{"op": op, "status": "ok", "dst": map[string]any{"root": root, "path": path}})
	}
	state := func() string {
		return q1(t, ix, `SELECT status||' '||COALESCE(root, '-')||'/'||COALESCE(rel_path, '-') FROM files WHERE file_id = ?`, f) + ", " +
			q1(t, ix, `SELECT status||' '||version||' '||rel_path FROM review_items WHERE id = 'rv-000001'`) + ", " +
			q1(t, ix, `SELECT COALESCE(group_concat(rel_path||' '||why||' '||review_id), '') FROM trash`) + ", " +
			q1(t, ix, `SELECT COALESCE(group_concat(done_path), '') FROM (SELECT done_path FROM upload_discard ORDER BY done_path)`)
	}
	want := func(what, s string) {
		t.Helper()
		if got := state(); got != s {
			t.Errorf("%s: %s, want %s", what, got, s)
		}
	}
	c.d("ingest_result", f, map[string]any{"status": "ok", "done_path": "_ingested/2026-12/a.pdf"})
	c.d("ingest_result", f, map[string]any{"status": "duplicate_skipped", "done_path": "_ingested/2026-12/b.pdf"})
	c.d("ingest_result", f, map[string]any{"status": "failed", "done_path": nil})
	c.d("file_detected", f, map[string]any{"original_name": "a.pdf", "type": "pdf"})
	move("to_review", "review", "f_a.pdf")
	c.d("review_created", f, map[string]any{"review_id": "rv-000001", "reason": "no_rule", "virtual": false})
	move("delete", "trash", "f_a.pdf")
	apply()
	want("delete", "gone trash/f_a.pdf, trashed 2 f_a.pdf, f_a.pdf delete rv-000001, _ingested/2026-12/a.pdf,_ingested/2026-12/b.pdf")
	c.d("ingest_discarded", f, map[string]any{"done_path": "_ingested/2026-12/a.pdf", "status": "failed"})
	c.d("ingest_discarded", f, map[string]any{"done_path": "_ingested/2026-12/b.pdf", "status": "trashed"})
	apply()
	want("discarded", "gone trash/f_a.pdf, trashed 2 f_a.pdf, f_a.pdf delete rv-000001, _ingested/2026-12/a.pdf")
	move("restore", "review", "f_a_2.pdf")
	apply()
	want("restore", "review review/f_a_2.pdf, open 3 f_a_2.pdf, , ")
	move("return", "trash", "f_a.pdf")
	apply()
	// The same document arrives again: its old file in the trash is still purged, and only that.
	c.d("file_detected", f, map[string]any{"original_name": "a.pdf", "type": "pdf"})
	c.d("action_result", f, map[string]any{"op": "purge", "status": "ok", "src": map[string]any{"root": "trash", "path": "f_a.pdf"}, "dst": nil})
	apply()
	want("purge", "inbox inbox/a.pdf, trashed 4 f_a_2.pdf, , _ingested/2026-12/a.pdf,_ingested/2026-12/b.pdf")
}

// An index from before C143 keeps its review items.
func TestMigrateReviewItems(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tidysafe.db")
	db, err := sql.Open("sqlite", dsn(path, false, "OFF"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"migrations/0001.sql", "migrations/0002.sql"} {
		b, _ := migrations.ReadFile(f)
		if _, err := db.Exec(string(b)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL);
		INSERT INTO schema_migrations VALUES (1, 'x'), (2, 'x');
		INSERT INTO review_items(id, file_id, rel_path, created_seq, created_at, reason, status, version) VALUES ('rv-000004', 'f', 'x.pdf', 9, 'now', 'no_rule', 'unfiled', 3)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	ix, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ix.Close()
	if got := q1(t, ix, `SELECT id||' '||rel_path||' '||created_seq||' '||status||' '||version FROM review_items`); got != "rv-000004 x.pdf 9 unfiled 3" {
		t.Error(got)
	}
}

// An index from before C264 keeps its keys, and takes those of contracts.
func TestMigrateSenderKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tidysafe.db")
	db, err := sql.Open("sqlite", dsn(path, false, "OFF"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"migrations/0001.sql", "migrations/0002.sql", "migrations/0003.sql"} {
		b, _ := migrations.ReadFile(f)
		if _, err := db.Exec(string(b)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL);
		INSERT INTO schema_migrations VALUES (1, 'x'), (2, 'x'), (3, 'x');
		INSERT INTO sender_keys(file_id, kind, hash) VALUES ('f', 'iban', 'a'), ('f', 'client', 'b')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	ix, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ix.Close()
	if got := q1(t, ix, `SELECT GROUP_CONCAT(kind||hash, ' ') FROM (SELECT * FROM sender_keys ORDER BY kind)`); got != "clientb ibana" {
		t.Error(got)
	}
	if _, err := ix.DB().Exec(`INSERT INTO sender_keys(file_id, kind, hash) VALUES ('f', 'contract', 'c')`); err != nil {
		t.Error(err)
	}
}
