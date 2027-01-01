package index

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/journal"
)

const propertyEvents = 10000

// gen produces a random but consistent event stream: every action_result and review event
// refers to a known file or review item, locations collide on purpose (claimLoc), and all
// projection branches are exercised.
type gen struct {
	r       *rand.Rand
	files   []string
	reviews []string
	nextF   int
	nextRV  int
}

type genEvent struct {
	event, actor, fileID string
	data                 map[string]any
}

func (g *gen) file() string {
	if len(g.files) == 0 || g.r.IntN(5) == 0 {
		g.nextF++
		id := fid(1000 + g.nextF)
		g.files = append(g.files, id)
		return id
	}
	return g.files[g.r.IntN(len(g.files))]
}

func (g *gen) pick(xs ...string) string { return xs[g.r.IntN(len(xs))] }

func (g *gen) loc(root string) map[string]any {
	// Few distinct paths, so different files compete for the same location.
	return map[string]any{"root": root, "path": fmt.Sprintf("%s/%d/doc%d.pdf", g.pick("Rechnungen", "Steuern", "Bank"), 2020+g.r.IntN(3), g.r.IntN(30))}
}

func (g *gen) next() genEvent {
	d := journal.ActorDaemon
	switch n := g.r.IntN(100); {
	case n < 12:
		return genEvent{"file_detected", d, g.file(), map[string]any{"original_name": fmt.Sprintf("scan%d.pdf", g.r.IntN(40)), "size": g.r.IntN(1000), "type": "pdf"}}
	case n < 18:
		keys := []any{}
		if g.r.IntN(2) == 0 {
			keys = append(keys, map[string]any{"kind": g.pick("iban", "qr_iban"), "hash": fmt.Sprintf("%x", g.r.Uint64())})
		}
		return genEvent{"extraction_done", d, g.file(), map[string]any{"sender_keys": keys, "page_count": 1}}
	case n < 28:
		m := g.pick("rule", "archive", "llm")
		data := map[string]any{"method": m, "category": g.pick("rechnung", "steuern", "kontoauszug"), "issuer": g.pick("Musterwerk", "Bank AG", "Versicherung")}
		if m == "rule" {
			data["rule_id"] = fmt.Sprintf("r-%04d", g.r.IntN(5))
		}
		return genEvent{"classification", d, g.file(), data}
	case n < 38:
		return genEvent{"decision", d, g.file(), map[string]any{"decision": g.pick("file", "review", "duplicate"), "date": fmt.Sprintf("2026-%02d-01", 1+g.r.IntN(12)),
			"issuer_text": g.pick("musterwerk", "bank ag", ""), "mode": g.pick("dry_run", "live", "supervised")}}
	case n < 55:
		op := g.pick("file", "resolve", "undo", "to_review", "to_duplicates", "to_review", "delete", "return", "restore", "purge")
		root := map[string]string{"file": "archive_root", "resolve": "archive_root", "undo": "review", "to_review": "review", "to_duplicates": "duplicates",
			"delete": "trash", "return": "trash", "restore": "review", "purge": "trash"}[op]
		status := g.pick("ok", "ok", "ok", "recovered_ok", "dry_run", "collision", "failed")
		data := map[string]any{"op": op, "status": status, "dst": g.loc(root)}
		if op == "purge" {
			data["src"], data["dst"] = data["dst"], nil
		}
		if status == "failed" {
			data["error"] = map[string]any{"code": g.pick("blocked", "io")}
		}
		actor := d
		if op == "resolve" || op == "undo" {
			actor = journal.ActorUser
		}
		return genEvent{"action_result", actor, g.detectedFile(), data}
	case n < 62:
		g.nextRV++
		id := fmt.Sprintf("rv-%06d", g.nextRV)
		g.reviews = append(g.reviews, id)
		return genEvent{"review_created", d, g.detectedFile(), map[string]any{"review_id": id, "reason": "low_confidence", "fields": []any{"date"},
			"proposal": map[string]any{"method": g.pick("llm", "rule", "archive"), "category": "rechnung"}, "virtual": g.r.IntN(3) == 0}}
	case n < 68 && len(g.reviews) > 0:
		id := g.reviews[g.r.IntN(len(g.reviews))]
		return genEvent{"review_resolved", journal.ActorUser, "", map[string]any{"review_id": id, "action": g.pick("approve", "file", "unfile", "reopen", "vanished"),
			"values":      map[string]any{"category": g.pick("rechnung", "steuern"), "issuer": g.pick("Musterwerk", "Bank AG")},
			"issuer_text": "musterwerk", "dir_pattern": g.pick("", "Wohnen/{year}"), "corrected": g.r.IntN(2) == 0}}
	case n < 72:
		data := map[string]any{"from": g.loc("archive_root"), "to": g.loc("archive_root"), "how": "rename"}
		if g.r.IntN(2) == 0 {
			data["learned"] = map[string]any{"category_after": g.pick("", "steuern"), "dir_pattern": "Steuern/{year}", "name_pattern": ""}
		}
		return genEvent{"archive_moved", d, g.detectedFile(), data}
	case n < 74:
		return genEvent{"archive_removed", d, g.detectedFile(), map[string]any{"from": g.loc("archive_root"), "was_reference": g.r.IntN(2) == 0}}
	case n < 77:
		data := map[string]any{"to": g.loc("archive_root"), "size": 3, "type": "pdf"}
		if g.r.IntN(3) == 0 {
			data["trigger"] = "index_archive"
		}
		return genEvent{"archive_added", d, g.file(), data}
	case n < 79:
		return genEvent{"retry", journal.ActorUser, g.detectedFile(), nil}
	case n < 82:
		return genEvent{"attention_changed", d, "", map[string]any{"kind": g.pick("llm_unavailable", "archive_unavailable", "disk_low"), "active": g.r.IntN(2) == 0, "severity": "warning", "detail": "x"}}
	case n < 84:
		return genEvent{g.pick("halted", "resumed"), d, "", map[string]any{"reason": "journal_failure"}}
	case n < 85:
		return genEvent{"kill_switch", d, "", map[string]any{"present": g.r.IntN(2) == 0}}
	case n < 87:
		return genEvent{g.pick("seen", "log_seen"), journal.ActorUser, "", map[string]any{"from_seq": 1, "to_seq": g.r.IntN(5000)}}
	case n < 89:
		return genEvent{"config_loaded", d, "", map[string]any{"policy_sha256": g.pick("p1", "p2"), "rules_sha256": g.pick("r1", "r2"), "mode": g.pick("dry_run", "supervised", "live"), "fingerprint": g.pick("fA", "fB", "fC")}}
	case n < 90:
		return genEvent{"mode_changed", d, "", map[string]any{"from": "dry_run", "to": g.pick("supervised", "live")}}
	case n < 92:
		return genEvent{"ingest_result", journal.ActorIngest, "", map[string]any{"status": g.pick("ok", "duplicate_skipped", "failed", "content_changed")}}
	case n < 93:
		return genEvent{g.pick("ingest_started", "ingest_stopped"), d, "", map[string]any{"reason": "stale"}}
	case n < 95:
		return genEvent{"run_finished", d, "", map[string]any{"duration_ms": 3, "counts": map[string]any{"filed": g.r.IntN(3), "review": g.r.IntN(3), "errors": g.r.IntN(2)}}}
	case n < 97:
		return genEvent{"health", d, "", map[string]any{"component": "ollama", "ok": g.r.IntN(2) == 0}}
	default:
		return genEvent{g.pick("run_started", "action_intent", "mkdir", "file_skipped", "undo", "error"), d, "", map[string]any{"x": 1}}
	}
}

// detectedFile returns a file that has had file_detected or archive_added (rows exist).
func (g *gen) detectedFile() string {
	if len(g.files) == 0 {
		return g.file()
	}
	return g.files[g.r.IntN(len(g.files))]
}

// genRecords returns propertyEvents chained records; file_detected is emitted for every new
// file before its first other event, so projections that need a row find one.
func genRecords(t *testing.T, seed uint64) []journal.Record {
	t.Helper()
	g := &gen{r: rand.New(rand.NewPCG(seed, seed^0x9e3779b9))}
	c := &chain{t: t}
	known := map[string]bool{}
	for len(c.recs) < propertyEvents {
		e := g.next()
		if e.fileID != "" && !known[e.fileID] && e.event != "file_detected" && e.event != "archive_added" {
			c.d("file_detected", e.fileID, map[string]any{"original_name": "first.pdf", "type": "pdf"})
		}
		if e.fileID != "" {
			known[e.fileID] = true
		}
		if e.event == "review_resolved" {
			e.fileID = "" // resolved items refer to their file through review_items
		}
		c.add(e.event, e.actor, e.fileID, e.data)
	}
	return c.recs[:propertyEvents]
}

// dump renders every table in a stable order, for comparing two indexes.
func dump(t *testing.T, ix *Index) string {
	t.Helper()
	rows, err := ix.db.Query(`SELECT name FROM sqlite_master WHERE type='table' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var n string
		rows.Scan(&n)
		tables = append(tables, n)
	}
	rows.Close()
	var b strings.Builder
	for _, table := range tables {
		rs, err := ix.db.Query(`SELECT * FROM "` + table + `"`)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := rs.Columns()
		var lines []string
		for rs.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rs.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			lines = append(lines, fmt.Sprintf("%v", vals))
		}
		rs.Close()
		sort.Strings(lines)
		fmt.Fprintf(&b, "## %s (%d)\n%s\n", table, len(lines), strings.Join(lines, "\n"))
	}
	return b.String()
}

func firstDiff(a, b string) string {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := 0; i < len(al) && i < len(bl); i++ {
		if al[i] != bl[i] {
			return fmt.Sprintf("line %d:\n live:   %s\n replay: %s", i+1, al[i], bl[i])
		}
	}
	return fmt.Sprintf("lengths %d vs %d lines", len(al), len(bl))
}

// TestReplayEqualsLive is the M0 property: the live index (reopened at random points, with
// rejected out-of-order records in between) equals a fresh replay of the same journal.
func TestReplayEqualsLive(t *testing.T) {
	recs := genRecords(t, 42)
	dir := t.TempDir()

	// The replay is a database of its own, so it is built beside the live one.
	replay, err := Open(filepath.Join(dir, "replay.db"), withSynchronousOff())
	if err != nil {
		t.Fatal(err)
	}
	defer replay.Close()
	replayed := make(chan error, 1)
	go func() {
		for _, rec := range recs {
			if err := replay.Apply(rec); err != nil {
				replayed <- fmt.Errorf("replay seq %d (%s): %w", rec.Seq, rec.Event, err)
				return
			}
		}
		replayed <- nil
	}()

	path := filepath.Join(dir, "live.db")
	live, err := Open(path, withSynchronousOff())
	if err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewPCG(7, 7))
	for i, rec := range recs {
		if i > 0 && r.IntN(50) == 0 {
			if err := live.Apply(recs[r.IntN(i)]); !errors.Is(err, ErrOutOfOrder) {
				t.Fatalf("old record re-applied: %v", err)
			}
		}
		if err := live.Apply(rec); err != nil {
			t.Fatalf("live seq %d (%s): %v", rec.Seq, rec.Event, err)
		}
		if r.IntN(1000) == 0 { // restart of the daemon
			live.Close()
			if live, err = Open(path, withSynchronousOff()); err != nil {
				t.Fatal(err)
			}
		}
	}
	defer live.Close()
	if err := <-replayed; err != nil {
		t.Fatal(err)
	}

	a, b := dump(t, live), dump(t, replay)
	if a != b {
		t.Fatalf("replay differs from live: %s", firstDiff(a, b))
	}
	// The stream must actually exercise the projections.
	for _, q := range []string{
		`SELECT COUNT(*) FROM files WHERE status='archived'`, `SELECT COUNT(*) FROM files WHERE status='gone'`,
		`SELECT COUNT(*) FROM files WHERE status='blocked'`, `SELECT COUNT(*) FROM review_items WHERE status='resolved'`,
		`SELECT COUNT(*) FROM dryrun_memo`, `SELECT COUNT(*) FROM approvals`, `SELECT COUNT(*) FROM sender_keys`,
		`SELECT COUNT(*) FROM files WHERE root IS NULL AND status<>'gone'`,
	} {
		if q1(t, live, q) == "0" {
			t.Errorf("generator never reached: %s", q)
		}
	}
	if seq, _, _ := live.Tail(); seq != propertyEvents {
		t.Errorf("tail = %d", seq)
	}
}

// TestRebuildFromJournal writes a real journal (unix: flock) and checks CatchUp and Rebuild
// (`tidysafe reindex`) against the live index. Runs on the Mac (D28).
func TestRebuildFromJournal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the journal needs unix file locking (SPEC D7); run on the Mac")
	}
	gen := genRecords(t, 99)
	dir := t.TempDir()
	audit := filepath.Join(dir, "audit")
	os.Mkdir(audit, 0o700)
	clk := clock.NewFake(t0)
	j, _, err := journal.Open(audit, clk)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "tidysafe.db")
	live, err := Open(path, withSynchronousOff())
	if err != nil {
		t.Fatal(err)
	}
	for i, g := range gen {
		ev := journal.Event{Event: g.Event, Actor: g.Actor, Data: g.Data}
		if g.ActorID != nil {
			ev.ActorID = *g.ActorID
		}
		if g.FileID != nil {
			ev.FileID = *g.FileID
		}
		rec, err := j.Append(ev)
		if err != nil {
			t.Fatal(err)
		}
		clk.Advance(37 * time.Hour / 10) // crosses month files
		if i < propertyEvents-500 {      // the index falls behind for the last 500 records
			if err := live.Apply(rec); err != nil {
				t.Fatalf("seq %d: %v", rec.Seq, err)
			}
		}
	}
	j.Close()
	n, err := live.CatchUp(audit)
	if err != nil || n != 500 {
		t.Fatalf("CatchUp applied %d, %v; want 500", n, err)
	}
	liveDump := dump(t, live)
	live.Close()

	rebuilt, err := Rebuild(path, audit, t0, withSynchronousOff())
	if err != nil {
		t.Fatal(err)
	}
	defer rebuilt.Close()
	if got := dump(t, rebuilt); got != liveDump {
		t.Fatalf("rebuilt index differs: %s", firstDiff(liveDump, got))
	}
	if _, err := os.Stat(path + ".bak-20261207T100000Z"); err != nil {
		t.Errorf("old index not kept: %v", err)
	}
	files, _ := filepath.Glob(filepath.Join(audit, "*.jsonl"))
	if len(files) < 3 {
		t.Errorf("journal has %d month files; the test should cross months", len(files))
	}
}
