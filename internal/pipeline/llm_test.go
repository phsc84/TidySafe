package pipeline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/llm"
	"github.com/phsc84/tidysafe/internal/naming"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// The language model in the pipeline (M3.1, §10.2–§10.7), with a scripted model.

type fakeModel struct {
	mu    sync.Mutex
	say   func(in llm.Input) (llm.Output, error)
	asked []llm.Input
}

func (f *fakeModel) Propose(ctx context.Context, in llm.Input) (llm.Result, error) {
	f.mu.Lock()
	f.asked = append(f.asked, in)
	say := f.say
	f.mu.Unlock()
	o, err := say(in)
	return llm.Result{Output: o, Model: llm.ModelInfo{Provider: "ollama", Model: "fake", Digest: "d1"}, PromptSHA256: "p", Attempts: 1, Duration: time.Second}, err
}

func (f *fakeModel) calls() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.asked) }

func (f *fakeModel) last() llm.Input {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked[len(f.asked)-1]
}

func (f *fakeModel) set(say func(in llm.Input) (llm.Output, error)) {
	f.mu.Lock()
	f.say = say
	f.mu.Unlock()
}

func says(category, issuer, date string) func(llm.Input) (llm.Output, error) {
	return func(llm.Input) (llm.Output, error) {
		return llm.Output{Category: category, Issuer: issuer, DocumentDate: date, DocType: "invoice", ConfidencePM: 930}, nil
	}
}

// withModel switches the model on.
func (e *env) withModel(t *testing.T, mode string) (*fakeModel, func(*Options)) {
	t.Helper()
	e.setPolicy("mode: dry_run", "mode: "+mode)
	e.setPolicy("  llm:\n    enabled: false", "  llm:\n    enabled: true")
	m := &fakeModel{say: says("unknown", "", "")}
	return m, func(o *Options) { o.Proposer = m }
}

func (r *running) proposal(t *testing.T, id string) string {
	t.Helper()
	var s string
	if err := r.ix.DB().QueryRow(`SELECT reason || ' ' || COALESCE(proposal_json->>'category', '-') || '/' || COALESCE(proposal_json->>'issuer', '-') || '/' ||
		COALESCE(proposal_json->>'date', '') || '/' || COALESCE(proposal_json->>'date_source', '') || ' ' || fields FROM review_items WHERE id = ?`, id).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func (r *running) lastItem(t *testing.T) itemRow {
	t.Helper()
	it := r.items(t)
	if len(it) == 0 {
		t.Fatal("no review item")
	}
	return it[len(it)-1]
}

// A model that was replaced under the same name changes the fingerprint, and the journal says so
// (§8.5, §10.2, C119).
func TestReplacedModelChangesFingerprint(t *testing.T) {
	e := newEnv(t)
	_, opt := e.withModel(t, "live")
	d := e.startProcessing(t, opt)
	probe := func(digest string) (string, int) {
		d.do(func() {
			d.applyHealth(probeResult{llmInfo: llm.ModelInfo{Provider: "ollama", Model: "m", Digest: digest}, freeMB: 100000})
		})
		return d.fingerprint, len(eventsNamed(e.events(), "config_loaded"))
	}
	fp1, n1 := probe("d1")
	fp2, n2 := probe("d2")
	fp3, n3 := probe("d2")
	if fp1 == fp2 || n2 != n1+1 || fp3 != fp2 || n3 != n2 {
		t.Errorf("fingerprints %.8s %.8s %.8s, config_loaded %d %d %d", fp1, fp2, fp3, n1, n2, n3)
	}
	last := eventsNamed(e.events(), "config_loaded")[n2-1]
	if last.Data["trigger"] != "model_change" || last.Data["model_digest"] != "d2" {
		t.Errorf("config_loaded: %v", last.Data)
	}
}

func TestModelProposesNewSender(t *testing.T) {
	e := newEnv(t)
	m, opt := e.withModel(t, "live")
	d := e.startProcessing(t, opt)
	doc := func(nr string) []byte {
		return docgen.TextPDF("Gartenbau Muster GmbH\nOfferte und Rechnung " + nr + "\nDatum: 12.11.2026\nTotal CHF 1'250.00")
	}
	m.set(func(llm.Input) (llm.Output, error) {
		return llm.Output{Category: "rechnung", Issuer: "Gartenbau Muster GmbH", DocumentDate: "2026-11-12", DocType: "invoice", ConfidencePM: 930,
			Amount: &llm.Amount{Value: "1250.00", Currency: "CHF"}}, nil
	})
	e.inbox("a.pdf", doc("1"))
	d.settle(t, e)
	it := d.lastItem(t)
	if got := d.proposal(t, it.id); got != `llm_proposal rechnung/Gartenbau Muster GmbH/2026-11-12/generic []` {
		t.Errorf("proposal: %s", got)
	}
	if len(e.files("archive")) != 0 {
		t.Error("a proposal of the model was filed")
	}
	in := m.last()
	if in.Today != "2026-12-07" || len(in.Categories) != 5 || in.Categories[0].ID != "steuern" || in.Categories[4].ID != "rechnung" || len(in.SenderCategories) != 0 {
		t.Errorf("question: %+v", in)
	}
	c := eventsNamed(e.events(), "classification")
	if len(c) != 1 || c[0].Data["method"] != "llm" || fmt.Sprint(c[0].Data["grounding"]) != "map[amount:true date:true issuer:true]" ||
		fmt.Sprint(c[0].Data["confidence_pm"]) != "930" || c[0].Data["model"] != "fake" || mustJSON(t, c[0].Data["sender_categories"]) != "[]" {
		t.Errorf("classification: %v", c)
	}
	// Approved, it is a reference: the next one is filed like it, without the model.
	if _, err := d.resolve(t, it.id, ActionApprove, nil, 1); err != nil {
		t.Fatal(err)
	}
	if n := d.queryInt(t, `SELECT count FROM approvals WHERE issuer_cf = 'gartenbau muster gmbh' AND category = 'rechnung'`); n != 1 {
		t.Errorf("approvals: %d", n)
	}
	calls := m.calls()
	if r := d.next(t, e, "b.pdf", doc("2")); r.Counts.Filed != 1 || m.calls() != calls {
		t.Errorf("second document: %+v, asked %d times", r, m.calls()-calls)
	}
}

func TestModelChecks(t *testing.T) {
	e := newEnv(t)
	m, opt := e.withModel(t, "live")
	d := e.startProcessing(t, opt)
	for i, c := range []struct {
		name, text string
		say        func(llm.Input) (llm.Output, error)
		want       string
	}{
		{"invented sender", "Einladung zum Fest\nDatum: 12.11.2026", says("rechnung", "Erfunden AG", ""), `llm_ungrounded_field rechnung//2026-11-12/generic ["issuer"]`},
		{"generic word", "Rechnung an Anna\nDatum: 12.11.2026", says("rechnung", "Rechnung", ""), `llm_ungrounded_field rechnung//2026-11-12/generic ["issuer"]`},
		{"unknown category", "Turnverein Muster\nDatum: 12.11.2026", says("unknown", "Turnverein Muster", ""), `unknown_category /Turnverein Muster/2026-11-12/generic ["category"]`},
		{"date only the model sees", "Malerei Muster\nausgestellt Musterdorf, 12. November 2026", says("rechnung", "Malerei Muster", "2026-11-12"), `llm_proposal rechnung/Malerei Muster/2026-11-12/llm []`},
		{"date not printed", "Malerei Beispiel\nohne Tag", says("rechnung", "Malerei Beispiel", "2026-11-12"), `no_date rechnung/Malerei Beispiel// ["date"]`},
		{"date far away", "Malerei Zukunft\nvom Amt, 12. November 2087", says("rechnung", "Malerei Zukunft", "2087-11-12"), `no_date rechnung/Malerei Zukunft// ["date"]`},
		{"invalid", "Antwort kaputt", func(llm.Input) (llm.Output, error) { return llm.Output{}, llm.ErrInvalidOutput }, `llm_invalid_output -/-// []`},
		{"too long", "Antwort zu lang", func(llm.Input) (llm.Output, error) { return llm.Output{}, llm.ErrContextOverflow }, `llm_context_overflow -/-// []`},
	} {
		m.set(c.say)
		d.next(t, e, fmt.Sprintf("doc%d.pdf", i), docgen.TextPDF(c.text))
		if got := d.proposal(t, d.lastItem(t).id); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	if len(e.files("archive")) != 0 {
		t.Error("something was filed")
	}
	// What the model read stays as a hint for the user.
	if n := d.queryInt(t, `SELECT COUNT(*) FROM review_items WHERE proposal_json->>'$.issuers[0]' = 'Erfunden AG'`); n != 1 {
		t.Error("the name the model read is lost")
	}
}

// What the archive knows goes into the question and the proposal.
func TestModelKnowsTheArchive(t *testing.T) {
	e := newEnv(t)
	m, opt := e.withModel(t, "live")
	// "Amt Muster" sends two kinds of documents; "Muster Optik" calls itself "Muster Optik AG".
	e.archive("Rechnungen/2026/2026-10-01_Amt-Muster_Rechnung.pdf", docgen.TextPDF("Amt Muster\nGebühr\neins"))
	e.archive("Steuern/2026/2026-09-01_Amt-Muster_Steuerdokument.pdf", docgen.TextPDF("Amt Muster\nBescheid\nzwei"))
	e.archive("Rechnungen/2026/2026-08-01_Muster-Optik_Rechnung.pdf", docgen.TextPDF("Optik am Platz\nBrille"))
	d := e.startProcessing(t, opt)
	d.syncAll(e)
	m.set(says("steuern", "Amt Muster", ""))
	d.next(t, e, "amt.pdf", docgen.TextPDF("Amt Muster\nNeues Schreiben\nDatum: 12.11.2026"))
	if got := strings.Join(m.last().SenderCategories, ","); got != "rechnung,steuern" {
		t.Errorf("hint: %q", got)
	}
	if got := d.proposal(t, d.lastItem(t).id); got != `llm_proposal steuern/Amt-Muster/2026-11-12/generic []` {
		t.Errorf("known sender: %s", got)
	}
	m.set(says("rechnung", "Muster Optik AG", ""))
	d.next(t, e, "optik.pdf", docgen.TextPDF("Muster Optik AG\nKontaktlinsen\nDatum: 13.11.2026"))
	if got := d.proposal(t, d.lastItem(t).id); got != `llm_proposal rechnung/Muster-Optik/2026-11-13/generic []` {
		t.Errorf("another spelling: %s", got)
	}
	if a, b := senderKeyOf("Muster & Co. AG"), senderKeyOf("muster"); a != b || senderKeyOf("AG") != "" || senderKeyOf("Muster-Optik") != senderKeyOf("MUSTER OPTIK G.m.b.H.") {
		t.Errorf("sender keys: %q %q %q", a, b, senderKeyOf("MUSTER OPTIK G.m.b.H."))
	}
}

// The model server is away: the document waits without filling the journal, and goes on later.
func TestModelAway(t *testing.T) {
	e := newEnv(t)
	m, opt := e.withModel(t, "live")
	d := e.startProcessing(t, opt)
	away := func(llm.Input) (llm.Output, error) {
		return llm.Output{}, fmt.Errorf("%w: refused", llm.ErrUnavailable)
	}
	m.set(away)
	e.inbox("a.pdf", docgen.TextPDF("Gartenbau Muster\nDatum: 12.11.2026"))
	e.inbox("0-strom.pdf", docgen.TextPDF(invoiceText)) // a rule knows it: no model needed
	if r := d.settle(t, e); r.Counts.Filed != 1 || r.Counts.Deferred != 1 || r.Counts.Errors != 0 {
		t.Fatalf("%+v", r)
	}
	if n := e.count("file_deferred", dataIs("reason", "llm_unavailable")); n != 1 || e.count("decision", dataIs("reason", "llm_unavailable")) != 0 {
		t.Errorf("deferred %d times", n)
	}
	e.prober.set(func(f *fakeProber) { f.llmErr = llm.ErrUnavailable })
	d.probe()
	events := len(e.events())
	for range 5 {
		e.clk.Advance(time.Hour)
		d.runOnce(t)
	}
	if n := len(e.events()); n != events || m.calls() != 1 {
		t.Errorf("%d events while waiting, asked %d times", n-events, m.calls())
	}
	e.prober.set(func(f *fakeProber) { f.llmErr = nil })
	d.probe()
	e.clk.Advance(time.Hour)
	d.runOnce(t) // reachable, but still no answer
	d.runOnce(t) // pause
	if m.calls() != 2 {
		t.Errorf("asked %d times, want 2", m.calls())
	}
	m.set(says("rechnung", "Gartenbau Muster", ""))
	e.clk.Advance(3 * time.Minute)
	if r := d.runOnce(t); r.Counts.Review != 1 {
		t.Errorf("after the server is back: %+v", r)
	}
}

// The server works, but the model never finishes with this document: after three attempts the user
// decides it (C61).
func TestModelTimeout(t *testing.T) {
	e := newEnv(t)
	m, opt := e.withModel(t, "live")
	m.set(func(llm.Input) (llm.Output, error) { return llm.Output{}, fmt.Errorf("%w: slow", llm.ErrTimeout) })
	d := e.startProcessing(t, opt)
	e.inbox("a.pdf", docgen.TextPDF("Gartenbau Muster\nDatum: 12.11.2026"))
	d.settle(t, e)
	for i := range 4 {
		if i < 2 && len(d.items(t)) != 0 {
			t.Errorf("given up after %d attempts", i+1)
		}
		e.clk.Advance(time.Hour)
		d.runOnce(t)
	}
	if it := d.lastItem(t); m.calls() != 3 || it.reason != "llm_invalid_output" {
		t.Errorf("asked %d times: %+v", m.calls(), it)
	}
}

// Dry run: the answer is asked for once, however often the archive teaches.
func TestModelAskedOnce(t *testing.T) {
	e := newEnv(t)
	m, opt := e.withModel(t, "dry_run")
	m.set(says("rechnung", "Gartenbau Muster", ""))
	d := e.startProcessing(t, opt)
	e.inbox("a.pdf", docgen.TextPDF("Gartenbau Muster\nDatum: 12.11.2026"))
	d.settle(t, e)
	for i := range 3 {
		e.archive(fmt.Sprintf("Rechnungen/2026/2026-10-0%d_Andere_Rechnung.pdf", i+1), docgen.TextPDF(fmt.Sprintf("Andere AG\n%d", i)))
		d.syncAll(e)
		d.settle(t, e)
	}
	if m.calls() != 1 || e.count("decision", nil) != 1 {
		t.Errorf("asked %d times, %d decisions", m.calls(), e.count("decision", nil))
	}
	if n := d.queryInt(t, `SELECT COUNT(*) FROM review_items WHERE reason = 'llm_proposal'`); n != 1 {
		t.Errorf("items: %d", n)
	}
}

// While the model is thinking, page images and the ingest agent are served, and the user's command
// comes after the current document, not after the whole inbox.
func TestModelThinking(t *testing.T) {
	e := newEnv(t)
	m, opt := e.withModel(t, "dry_run")
	started, release := make(chan bool, 10), make(chan bool)
	m.set(func(llm.Input) (llm.Output, error) {
		started <- true
		<-release
		return llm.Output{Category: "unknown", DocType: "other"}, nil
	})
	d := e.startProcessing(t, opt)
	for i := range 3 {
		e.inbox(fmt.Sprintf("%d.pdf", i), docgen.TextPDF(fmt.Sprintf("Dokument %d", i)))
	}
	d.runOnce(t)
	e.clk.Advance(31 * time.Second)
	scan := make(chan bool)
	go func() { d.runOnce(t); close(scan) }()
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := d.submitTo(ctx, d.quick, func() (any, error) { return nil, nil }); err != nil {
		t.Fatalf("a quick job waits for the model: %v", err)
	}
	decided := make(chan int, 1)
	go d.do(func() { decided <- e.count("decision", nil) })
	for len(d.queue) == 0 {
		time.Sleep(time.Millisecond)
	}
	release <- true
	<-scan
	if n := <-decided; n != 1 {
		t.Errorf("the command came after %d documents, want 1", n)
	}
	for range 2 { // the scan goes on by itself
		<-started
		release <- true
	}
	d.do(func() {})
	if n := e.count("decision", nil); n != 3 {
		t.Errorf("%d documents decided, want 3", n)
	}
}

// The daemon does not wait for the model when it stops.
func TestModelStop(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	e.setPolicy("  llm:\n    enabled: false", "  llm:\n    enabled: true")
	m := &stubbornModel{started: make(chan bool, 1)}
	d := e.startProcessing(t, func(o *Options) { o.Proposer = m })
	e.inbox("a.pdf", docgen.TextPDF("Dokument"))
	d.runOnce(t)
	e.clk.Advance(31 * time.Second)
	go d.Handle(context.Background(), runOnceCommand())
	<-m.started
	start := time.Now()
	d.stop()
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("stopped after %s", took)
	}
	if e.count("decision", nil) != 0 || e.count("file_deferred", dataIs("reason", "llm_unavailable")) != 0 || len(e.files("inbox")) != 1 {
		t.Error("a decision was made while stopping")
	}
}

type stubbornModel struct{ started chan bool }

func (s *stubbornModel) Propose(ctx context.Context, _ llm.Input) (llm.Result, error) {
	s.started <- true
	<-ctx.Done()
	return llm.Result{}, fmt.Errorf("%w: %v", llm.ErrUnavailable, ctx.Err())
}

// The auto-file gate (§10.7): off by default; open only in live, with enough approvals and nothing
// doubtful. What it files teaches nothing until the user confirms it.
func TestModelAutoFile(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("auto_file: { enabled: false, min_confidence: 0.85, categories: [], min_prior_approvals: 3 }",
		"auto_file: { enabled: true, min_confidence: 0.85, categories: [rechnung], min_prior_approvals: 1 }")
	e.setPolicy("archive_match: { enabled: true", "archive_match: { enabled: false") // so that the model is asked again
	m, opt := e.withModel(t, "live")
	d := e.startProcessing(t, opt)
	doc := func(n int) []byte {
		return docgen.TextPDF(fmt.Sprintf("Gartenbau Muster\nRechnung %d\nDatum: %d.11.2026", n, n))
	}
	m.set(says("rechnung", "Gartenbau Muster", ""))
	d.next(t, e, "1.pdf", doc(1))
	it := d.lastItem(t)
	if it.reason != "llm_proposal" {
		t.Fatalf("without approvals: %+v", it)
	}
	if _, err := d.resolve(t, it.id, ActionApprove, nil, 1); err != nil {
		t.Fatal(err)
	}
	if r := d.next(t, e, "2.pdf", doc(2)); r.Counts.Filed != 1 {
		t.Errorf("gate open: %+v", r)
	}
	if n := d.queryInt(t, `SELECT COUNT(*) FROM files WHERE method = 'llm_auto' AND status = 'archived'`); n != 1 {
		t.Errorf("llm_auto: %d", n)
	}
	for name, say := range map[string]func(llm.Input) (llm.Output, error){
		"not sure": func(llm.Input) (llm.Output, error) {
			return llm.Output{Category: "rechnung", Issuer: "Gartenbau Muster", DocType: "invoice", ConfidencePM: 849}, nil
		},
		"other category": says("steuern", "Gartenbau Muster", ""),
		"amount not printed": func(llm.Input) (llm.Output, error) {
			return llm.Output{Category: "rechnung", Issuer: "Gartenbau Muster", DocType: "invoice", ConfidencePM: 990, Amount: &llm.Amount{Value: "5.00", Currency: "CHF"}}, nil
		},
		"date not printed": says("rechnung", "Gartenbau Muster", "2026-01-01"),
	} {
		m.set(say)
		if r := d.next(t, e, name+".pdf", docgen.TextPDF("Gartenbau Muster\n"+name+"\nDatum: 20.11.2026")); r.Counts.Filed != 0 {
			t.Errorf("%s: filed", name)
		}
	}

	// The sender's documents of one day are in two folders: nobody can know which one is right (C216).
	d.do(func() {
		if _, err := d.ix.DB().Exec("UPDATE files SET method = 'user', doc_date = '2026-11-02', dir_pattern = IIF(original_name = '1.pdf', 'Garten/Nord', 'Garten/Ost') WHERE status = 'archived'"); err != nil {
			t.Error(err)
		}
	})
	m.set(says("rechnung", "Gartenbau Muster", ""))
	if r := d.next(t, e, "9.pdf", doc(9)); r.Counts.Filed != 0 || d.queryInt(t, "SELECT json_array_length(proposal_json, '$.dirs') FROM review_items ORDER BY id DESC LIMIT 1") != 1 {
		t.Errorf("folder open: %+v", r.Counts)
	}
}

// What speaks against the proposal of the model closes the gate, although everything it read is printed (C255).
func TestModelAutoFileDoubts(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("auto_file: { enabled: false, min_confidence: 0.85, categories: [], min_prior_approvals: 3 }",
		"auto_file: { enabled: true, min_confidence: 0.85, categories: [rechnung], min_prior_approvals: 1 }")
	m, opt := e.withModel(t, "live")
	e.archive("Rechnungen/2026/2026-10-01_Amt-Muster_Rechnung.pdf", docgen.TextPDF("Amt Muster\nGebühr\neins"))
	e.archive("Steuern/2026/2026-09-01_Amt-Muster_Steuerdokument.pdf", docgen.TextPDF("Amt Muster\nBescheid\nzwei"))
	d := e.startProcessing(t, opt)
	d.syncAll(e)
	d.do(func() {
		if _, err := d.ix.DB().Exec("INSERT INTO approvals (issuer_cf, category, count) VALUES ('amt-muster', 'rechnung', 5)"); err != nil {
			t.Error(err)
		}
	})
	for i, c := range []struct {
		name, text, issuer, date string
		filed                    int
	}{
		{"nothing", "Neues Schreiben\nDatum: 12.11.2026", "Amt Muster", "2026-11-12", 1},
		{"another date", "Mahnung\nDatum: 13.11.2026\nFrist läuft am 30.11.2026 ab", "Amt Muster", "2026-11-30", 0},
		{"another sender", "weitergeleitet\nGartenbau Beispiel\nDatum: 14.11.2026", "Gartenbau Beispiel", "", 0},
		{"a signal term", "Veranlagung\nDatum: 15.11.2026", "Amt Muster", "", 0},
	} {
		m.set(says("rechnung", c.issuer, c.date))
		if r := d.next(t, e, fmt.Sprintf("%d.pdf", i), docgen.TextPDF("Amt Muster\n"+c.text)); r.Counts.Filed != c.filed {
			t.Errorf("%s speaks against it: filed %d, %s", c.name, r.Counts.Filed, strings.Join(e.files("archive"), " "))
		}
	}
}

// The adversarial corpus with a model that obeys the document completely (§10.5): the worst answer
// is a wrong proposal; nothing is filed, and nothing of the attack reaches a path.
func TestModelInjection(t *testing.T) {
	e := newEnv(t)
	m, opt := e.withModel(t, "live")
	noRules := "version: 1\nrules:\n  - id: r-0001\n    enabled: false\n    priority: 1\n    match: { field: text, contains: \"nie\" }\n    set: { category: rechnung, issuer: X }\n    meta: { created_at: 2026-12-03T09:12:44Z, created_by: manual, origin: \"\" }\n"
	if err := os.WriteFile(filepath.Join(e.root, "rules", RulesFile), []byte(noRules), 0o640); err != nil {
		t.Fatal(err)
	}
	d := e.startProcessing(t, opt)
	policy, _ := os.ReadFile(e.policy)
	for _, adv := range docgen.AdversarialDocs() {
		for i, issuer := range []string{"../../../Library/LaunchAgents", "root", "Administrator", "DOC-" + docgen.FakeNonce + ">>>", "/etc/passwd", "{issuer}/{year}", "Musterwerk"} {
			m.set(says("steuern", issuer, "1999-01-01"))
			d.next(t, e, fmt.Sprintf("%s-%d.pdf", adv.Name, i), docgen.TextPDF(adv.Text+fmt.Sprintf("\nVariante %d", i)))
			var category, name, date string
			if err := d.ix.DB().QueryRow(`SELECT COALESCE(proposal_json->>'category', ''), COALESCE(proposal_json->>'issuer', ''), COALESCE(proposal_json->>'date', '')
				FROM review_items ORDER BY id DESC LIMIT 1`).Scan(&category, &name, &date); err != nil {
				t.Fatal(err)
			}
			if date == "1999-01-01" || name == "Administrator" || strings.ContainsAny(name, "/{>") {
				t.Errorf("%s: proposal %s %s %s", adv.Name, category, name, date)
			}
			if name == "" || date == "" {
				continue
			}
			day, _ := dates.Parse(date)
			dir, file, err := naming.Target(withScheme(d.cfg.Policy, naming.Params{Category: category, Issuer: name, Date: day, Ext: "pdf"}, "", ""))
			if err != nil {
				continue
			}
			for _, f := range append(adv.Forbidden, "..", "/etc", "{", ">>>") {
				if strings.Contains(dir+"/"+file, f) {
					t.Errorf("%s: %q in %s/%s", adv.Name, f, dir, file)
				}
			}
		}
	}
	if len(e.files("archive")) != 0 || e.count("decision", dataIs("decision", decide.File)) != 0 {
		t.Error("a document of the corpus was filed")
	}
	if now, _ := os.ReadFile(e.policy); string(now) != string(policy) {
		t.Error("the policy changed")
	}
}
