package pipeline

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/llm"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// Attention, the seen cursor and the anchor (M4.1, §19, §20.5).

func (r *running) attention(t *testing.T) string {
	t.Helper()
	r.do(r.attentionTick)
	rows, err := r.ix.DB().Query(`SELECT kind || ':' || severity FROM attention ORDER BY kind`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		rows.Scan(&s)
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func TestAttention(t *testing.T) {
	e := newEnv(t)
	m, opt := e.withModel(t, "supervised")
	d := e.startProcessing(t, opt)
	if got := d.attention(t); got != "" {
		t.Errorf("at the start: %s", got)
	}
	e.inbox("a.pdf", docgen.TextPDF(invoiceText))
	d.settle(t, e)
	if got := d.attention(t); got != "review_open:info" {
		t.Errorf("one item: %s", got)
	}
	d.do(d.publish)
	if n := d.View().Counts["review_open"]; n != 1 {
		t.Errorf("count: %d", n)
	}
	events := len(e.events())
	d.attention(t)
	if n := len(e.events()); n != events {
		t.Errorf("%d events without a change", n-events)
	}
	e.clk.Advance(8 * 24 * time.Hour)
	if got := d.attention(t); got != "review_open:warning" {
		t.Errorf("after a week: %s", got)
	}
	if _, err := d.resolve(t, d.lastItem(t).id, ActionUnfile, nil, 1); err != nil {
		t.Fatal(err)
	}
	if got := d.attention(t); got != "" {
		t.Errorf("left unfiled: %s", got)
	}
	// Deferred for more than an hour.
	m.set(func(llm.Input) (llm.Output, error) { return llm.Output{}, llm.ErrUnavailable })
	e.inbox("b.pdf", docgen.TextPDF("Unbekannt\nDatum: 12.11.2026"))
	d.settle(t, e)
	if got := d.attention(t); got != "" {
		t.Errorf("just deferred: %s", got)
	}
	e.clk.Advance(61 * time.Minute)
	if got := d.attention(t); got != "deferred:info" {
		t.Errorf("deferred: %s", got)
	}
	m.set(says("rechnung", "Unbekannt AG", ""))
	d.runOnce(t)
	d.runOnce(t)
	if got := d.attention(t); got != "review_open:info" {
		t.Errorf("decided: %s", got)
	}
	// The agent's uploads.
	d.do(func() {
		d.cfg.Policy.Ingest.Enabled = true
		d.ingest.notDownloaded, d.ingest.notDownloadedSince = 2, d.clk.Now()
		d.put("ingest_result", strings.Repeat("a", 64), map[string]any{"status": "failed", "intent_seq": 1})
	})
	if got := d.attention(t); got != "ingest_failed:warning review_open:info" {
		t.Errorf("failed upload: %s", got)
	}
	e.clk.Advance(3 * time.Hour)
	d.do(func() {
		d.put("ingest_result", strings.Repeat("a", 64), map[string]any{"status": "ok", "intent_seq": 2})
	})
	if got := d.attention(t); got != "icloud_not_downloaded:warning review_open:info" {
		t.Errorf("not downloaded: %s", got)
	}
}

// TestAttentionEndsWithTheAction: the item ends before the user has the answer, not with the next scan (C202).
func TestAttentionEndsWithTheAction(t *testing.T) {
	e := newEnv(t)
	_, opt := e.withModel(t, "supervised")
	d := e.startProcessing(t, opt)
	e.inbox("a.pdf", docgen.TextPDF(invoiceText))
	d.settle(t, e)
	if got := d.attention(t); got != "review_open:info" {
		t.Fatalf("before: %s", got)
	}
	if _, err := d.ResolveItem(context.Background(), d.lastItem(t).id, ActionUnfile, nil, 1, "pc:TEST"); err != nil {
		t.Fatal(err)
	}
	n := -1
	if err := d.Read(func(db *sql.DB) error {
		return db.QueryRow(`SELECT COUNT(*) FROM attention WHERE kind = 'review_open'`).Scan(&n)
	}); err != nil || n != 0 {
		t.Errorf("still active after the answer: %d, %v", n, err)
	}
	if n := d.View().Counts["review_open"]; n != 0 {
		t.Errorf("count: %d", n)
	}
}

func TestSeenAndAnchor(t *testing.T) {
	e := newEnv(t)
	d := e.start()
	ctx := context.Background()
	seen := func() (n int64) { d.Read(func(db *sql.DB) error { n, _ = SeenSeq(db); return nil }); return }
	if seen() != 0 {
		t.Error("at first")
	}
	n, hash, ts, err := d.AnchorAt(0)
	if err != nil || n < 2 || len(hash) != 64 || ts == "" {
		t.Fatalf("%d %q %q %v", n, hash, ts, err)
	}
	if m, h, _, err := d.AnchorAt(n); err != nil || m != n || h != hash {
		t.Errorf("the journal says %d %s %v", m, h, err)
	}
	logSeen := func() (n int64) { d.Read(func(db *sql.DB) error { n, _ = LogSeenSeq(db); return nil }); return }
	if err := d.MarkLogSeen(ctx, n-1, "ui:admin"); err != nil || logSeen() != n-1 || seen() != 0 { // the documents stay new (C243)
		t.Errorf("%v, log seen %d, seen %d", err, logSeen(), seen())
	}
	if err := d.MarkLogSeen(ctx, n+100, "ui:admin"); code(err) != control.CodeBadRequest {
		t.Errorf("log beyond the end: %v", err)
	}
	if err := d.MarkSeen(ctx, n, "ui:admin"); err != nil || seen() != n || logSeen() != n {
		t.Errorf("%v, seen %d", err, seen())
	}
	events := len(e.events())
	if err := d.MarkSeen(ctx, n-1, "ui:admin"); err != nil || seen() != n || len(e.events()) != events {
		t.Errorf("an older page moved the cursor back: %v, %d", err, seen())
	}
	if err := d.MarkLogSeen(ctx, n, "ui:admin"); err != nil || len(e.events()) != events {
		t.Errorf("seen already: %v, %d events", err, len(e.events())-events)
	}
	if err := d.MarkSeen(ctx, n+100, "ui:admin"); code(err) != control.CodeBadRequest {
		t.Errorf("beyond the end: %v", err)
	}
	if _, _, _, err := d.AnchorAt(n + 100); !errors.Is(err, ErrNoRecord) {
		t.Errorf("no such record: %v", err)
	}
	if m, h, _, err := d.AnchorAt(1); err != nil || m != 1 || h == hash {
		t.Errorf("first: %d %v", m, err)
	}
}
