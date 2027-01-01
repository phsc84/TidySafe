package pipeline

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/grounding"
	"github.com/phsc84/tidysafe/internal/journal/event"
	"github.com/phsc84/tidysafe/internal/llm"
	"github.com/phsc84/tidysafe/internal/scan"
)

// The language model in the pipeline (M3, §10.2–§10.7): asked only if neither a rule nor the
// archive decides. It proposes; what it says is checked against the document, and the user decides.

// Proposer classifies one document (*llm.Classifier; tests inject a fake).
type Proposer interface {
	Propose(ctx context.Context, in llm.Input) (llm.Result, error)
}

// senderHint is what the archive knows about a sender although it could not decide the category
// (§10.8 steps 4 and 5).
type senderHint struct {
	issuer, issuerText string
	categories         []string
	refs               []reference // latest first
	rejected           bool        // a signal term speaks against its only category (step 5)
}

// llmAnswer is a remembered answer: the same question gets the same answer (temperature 0), and
// while the archive teaches, a waiting document is decided again and again.
type llmAnswer struct {
	res llm.Result
	err error
}

// llmWait is a document that waits for the model server (row 19).
type llmWait struct {
	identity fsx.Identity
	state    string // rules, policy and references at that time
	next     time.Time
	tries    int
}

// modelState is what the worker remembers of the language model.
type modelState struct {
	question string               // policy, model and prompt the answers belong to
	answers  map[string]llmAnswer // by document and hint
	timeouts map[string]int       // like answers
	waiting  map[string]*llmWait  // inbox name → waits for the server
}

func newModelState() modelState {
	return modelState{answers: map[string]llmAnswer{}, timeouts: map[string]int{}, waiting: map[string]*llmWait{}}
}

// ask forgets the answers if another question is asked from now on.
func (m *modelState) ask(question string) {
	if m.question != question {
		m.question, m.answers, m.timeouts = question, map[string]llmAnswer{}, map[string]int{}
	}
}

// answered remembers an answer that would come again. One about time only counts after several tries.
func (m *modelState) answered(key string, a llmAnswer) llmAnswer {
	if errors.Is(a.err, llm.ErrTimeout) {
		if m.timeouts[key]++; m.timeouts[key] >= llmMaxTimeouts {
			a.err = fmt.Errorf("%w: no answer within the time limit", llm.ErrInvalidOutput)
		}
	}
	if a.err == nil || errors.Is(a.err, llm.ErrInvalidOutput) || errors.Is(a.err, llm.ErrContextOverflow) {
		m.answers[key] = a
	}
	return a
}

const (
	llmWaitMax = 30 * time.Minute
	// llmMaxTimeouts: a document on which the model runs into the time limit so often is too much
	// for it; the user decides. A server that is away does not count.
	llmMaxTimeouts = 3
)

func (d *Daemon) proposer() (Proposer, error) {
	if d.opts.Proposer != nil {
		return d.opts.Proposer, nil
	}
	l := d.cfg.Policy.Classification.LLM
	p, err := llm.New(llm.Config{Provider: l.Provider, Endpoint: l.Endpoint, Model: l.Model, ModelDigest: l.ModelDigest,
		DisableThinking: l.DisableThinking, Timeout: l.Timeout.D()})
	if err != nil {
		return nil, err
	}
	return &llm.Classifier{Provider: p, Model: llm.ModelInfo{Provider: l.Provider, Model: l.Model, Digest: d.modelDigest},
		Temperature: l.Temperature, Seed: l.Seed, NumCtx: l.NumCtx, MaxTokens: l.MaxTokens, MaxInputChars: l.MaxInputChars}, nil
}

// askLLM gets the answer for a document. While the model is thinking, which takes seconds, the
// worker serves the quick jobs (page images, ingest agent). It stops with the daemon.
func (d *Daemon) askLLM(fileID string, in llm.Input) (llm.Result, error) {
	f := d.fingerprintOf // without the rules: the model does not see them
	d.run.model.ask(strings.Join([]string{f.PolicySHA256, f.Provider, f.Model, f.ModelDigest, f.PromptSHA256}, "|"))
	key := fileID + "|" + strings.Join(in.SenderCategories, ",")
	if day := d.before(); day != "" {
		key += "|" + day // the self-test asks as on another day; its answers are not those for a waiting document (C263)
	}
	if a, ok := d.run.model.answers[key]; ok {
		return a.res, a.err
	}
	p, err := d.proposer()
	if err != nil {
		return llm.Result{}, err
	}
	ctx, cancel := context.WithCancel(d.ctx)
	defer cancel()
	done := make(chan llmAnswer, 1)
	go func() {
		res, err := p.Propose(ctx, in)
		done <- llmAnswer{res, err}
	}()
	for {
		select {
		case a := <-done:
			a = d.run.model.answered(key, a)
			return a.res, a.err
		case jb := <-d.quick:
			asOf := d.run.asOf
			d.run.asOf = nil // the job is not part of the self-test (C263)
			d.runJob(jb)
			d.run.asOf = asOf
		}
	}
}

// classifyLLM asks the model and checks its answer (§10.5).
func (d *Daemon) classifyLLM(s *study, hint *senderHint, w dates.Window) *decide.LLM {
	fileID, name, f := s.fileID, s.name, s.facts
	p := d.cfg.Policy
	in := llm.Input{Today: w.Today.String(), Text: f.Text, Categories: LLMCategories(p)}
	if hint != nil {
		in.SenderCategories = hint.categories
	}
	res, err := d.askLLM(fileID, in)
	switch {
	case errors.Is(err, llm.ErrContextOverflow):
		return &decide.LLM{Fail: decide.ReasonLLMContextOverflow}
	case errors.Is(err, llm.ErrInvalidOutput):
		return &decide.LLM{Fail: decide.ReasonLLMInvalidOutput}
	case err != nil:
		d.log.Warn("language model not available", "error", err.Error())
		return &decide.LLM{Fail: decide.ReasonLLMUnavailable}
	}

	o := res.Output
	out, checks, allGrounded := GroundLLM(p, f.Text, o, w)
	pr := &out.Proposal
	var known []reference
	switch {
	case hint != nil: // the archive knows the sender; only the category was open
		pr.Issuer, pr.IssuerText, pr.Issuers, known = hint.issuer, hint.issuerText, nil, hint.refs
	case pr.Issuer != "":
		if label, refs := d.knownSender(fileID, o.Issuer); label != "" {
			pr.Issuer, known = label, refs
		} else if d.ofMany(fileID, o.Issuer) { // the user's own street, not a sender (C265)
			pr.Issuer, pr.IssuerText, pr.Issuers = "", "", []string{o.Issuer}
			checks["issuer"], allGrounded = false, false
		}
	}
	schemeRef, date := "", d.docDate(s, pr.Category)
	if date == "" && out.Date != nil {
		date = out.Date.String()
	}
	if p.Categories[pr.Category].SeparateBy != "" {
		own := d.ownScheme(pr.Category, fileID, date)
		pr.DirPattern, pr.NamePattern, schemeRef = own.Dir, own.Name, own.Ref
	} else {
		known = slices.DeleteFunc(slices.Clone(known), func(r reference) bool { return r.category != pr.Category })
		if len(known) > 0 { // the sender's latest document of this category
			pr.NamePattern, schemeRef = d.clearName(known, f.Text, date), known[0].fileID
			pr.DirPattern, pr.Dirs = d.nextFolder(pr.Category, known, f.Text, date)
		}
	}
	out.Auto = allGrounded && len(pr.Dirs) == 0 && d.autoFile(pr) && !d.doubtful(f, pr, o.Issuer)
	senderCategories := in.SenderCategories
	if senderCategories == nil {
		senderCategories = []string{}
	}
	found := d.classification(name, "llm", pr.Category, pr.Issuer)
	found.SenderCategories = senderCategories
	found.DirPattern, found.NamePattern, found.SchemeRef = new(pr.DirPattern), new(pr.NamePattern), new(schemeRef)
	found.ByModel = &event.ByModel{Model: res.Model.Model, ModelDigest: res.Model.Digest, PromptSHA256: res.PromptSHA256, ConfidencePM: o.ConfidencePM,
		Grounding: checks, DocType: o.DocType, IssuerRead: o.Issuer, DateRead: o.DocumentDate, DurationMS: res.Duration.Milliseconds()}
	if res.MarginPM >= 0 {
		found.MarginPM = new(res.MarginPM)
	}
	s.note(found)
	return out
}

func LLMCategories(p *config.Policy) []llm.Category {
	var out []llm.Category
	for _, id := range p.CategoriesByPrecedence() {
		c := p.Categories[id]
		out = append(out, llm.Category{ID: id, Label: c.Label, Description: c.Description, Precedence: c.Precedence})
	}
	return out
}

// GroundLLM checks the model's answer against the document (§10.5): the proposal with what stands
// in it, the result of each check, and whether all of them passed.
func GroundLLM(p *config.Policy, text string, o llm.Output, w dates.Window) (*decide.LLM, map[string]bool, bool) {
	out := &decide.LLM{Proposal: decide.Proposal{Method: "llm", ConfidencePM: o.ConfidencePM}}
	pr := &out.Proposal
	if o.Category != "unknown" {
		pr.Category = o.Category
	}
	var words []string // category names are no senders
	for id, c := range p.Categories {
		words = append(words, id, c.Label)
	}
	all := grounding.Issuer(text, o.Issuer, words...)
	checks := map[string]bool{"issuer": all}
	if all {
		pr.Issuer, pr.IssuerText = o.Issuer, foldCase.String(o.Issuer)
	} else if o.Issuer != "" {
		pr.Issuers = []string{o.Issuer}
	}
	if o.DocumentDate != "" {
		date, err := dates.Parse(o.DocumentDate)
		ok := err == nil && w.Contains(date) && grounding.Date(text, date, w)
		if checks["date"] = ok; ok {
			out.Date = &date
		}
		all = all && ok
	}
	if o.Amount != nil {
		ok := grounding.Amount(text, o.Amount.Value)
		checks["amount"] = ok
		all = all && ok
	}
	return out, checks, all
}

// autoFile is the part of the auto-file gate (§10.7) about policy, confidence and approvals.
func (d *Daemon) autoFile(p *decide.Proposal) bool {
	af := d.cfg.Policy.Classification.LLM.AutoFile
	if !af.Enabled || float64(p.ConfidencePM) < af.MinConfidence*1000-0.5 {
		return false
	}
	allowed := false
	for _, c := range af.Categories {
		allowed = allowed || c == p.Category
	}
	return allowed && one[int](d, `SELECT count FROM approvals WHERE issuer_cf = ? AND category = ?`, foldCase.String(p.Issuer), p.Category) >= af.MinPriorApprovals
}

// doubtful reports whether something speaks against filing the model's proposal without the user (C255): a signal term
// of another category, or a sender in the document other than the one the archive knows it from.
func (d *Daemon) doubtful(f extract.Facts, p *decide.Proposal, read string) bool {
	return signalConflict(foldCase.String(f.TextHead), p.Category, d.cfg.Policy.Categories) ||
		!namesIssuer(read, p.Issuer) && !namesIssuer(read, p.IssuerText)
}

// legalForms are left out when two spellings of a sender are compared.
var legalForms = map[string]bool{"ag": true, "gmbh": true, "sa": true, "sagl": true, "sarl": true, "srl": true, "ltd": true, "limited": true, "llc": true,
	"inc": true, "se": true, "kg": true, "co": true, "corp": true, "bv": true, "spa": true, "eg": true, "ev": true, "est": true, "anstalt": true, "plc": true}

// senderKey reduces a name to its words without legal forms and punctuation.
func senderKeyOf(name string) string {
	var words []string
	for _, w := range strings.FieldsFunc(foldCase.String(strings.ReplaceAll(name, ".", "")), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if !legalForms[w] {
			words = append(words, w)
		}
	}
	return strings.Join(words, " ")
}

// knownSender finds the label the archive uses for a sender the model read, e.g. "Muster" for
// "Muster AG", with its references, latest first. "" if there is none, or more than one.
func (d *Daemon) knownSender(fileID, issuer string) (string, []reference) {
	key := senderKeyOf(issuer)
	if key == "" {
		return "", nil
	}
	all, err := d.queryRefs(`FROM files f WHERE f.file_id != ? AND `+refWhere+` ORDER BY COALESCE(f.doc_date, '') DESC, f.archived_seq DESC`, fileID)
	if err != nil {
		return "", nil
	}
	var refs []reference
	for _, r := range all {
		if r.issuer != "" && senderKeyOf(r.issuer) == key {
			refs = append(refs, r)
		}
	}
	if len(refs) == 0 || len(issuersOf(refs)) > 1 {
		return "", nil
	}
	return refs[0].issuer, refs
}

// minMany: a name at the beginning of the documents of so many senders is none of them.
const minMany = 4

// umlauts are written in both ways in addresses.
var umlauts = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue")

// ofMany reports whether a name stands at the beginning of the documents of many senders, such as the user's own name,
// street or town (C265).
func (d *Daemon) ofMany(fileID, name string) bool {
	refs, err := d.queryRefs(`FROM files f WHERE f.file_id != ? AND `+refWhere, fileID)
	if err != nil {
		return false
	}
	name = umlauts.Replace(foldCase.String(name))
	issuers := map[string]bool{}
	for _, r := range refs {
		if k := issuerKey(r.issuer); k != "" && !issuers[k] && containsWord(umlauts.Replace(d.profile(r.fileID).head), name) {
			issuers[k] = true
		}
	}
	return len(issuers) >= minMany
}

// decisionState changes when a document could be decided differently without the model.
func (d *Daemon) decisionState() string { return d.fingerprint + "|" + d.refsVersion() }

// waitForLLM remembers that a document waits for the model server. It is tried again after growing
// pauses, if the server is back or if rules or references have changed meanwhile.
func (d *Daemon) waitForLLM(e scan.Entry) {
	w := d.run.model.waiting[e.Name]
	if w == nil || w.identity != e.Info.Identity {
		w = &llmWait{identity: e.Info.Identity}
		d.run.model.waiting[e.Name] = w
	}
	w.state, w.next = d.decisionState(), d.clk.Now().Add(min(time.Minute<<min(w.tries, 5), llmWaitMax))
	w.tries++
}

func (d *Daemon) waitsForLLM(e scan.Entry) bool {
	w := d.run.model.waiting[e.Name]
	if w == nil || w.identity != e.Info.Identity {
		return false
	}
	h := d.health[compLLM]
	return d.clk.Now().Before(w.next) || h.known && !h.ok && w.state == d.decisionState()
}

// llmEnabled: the model may be asked.
func llmEnabled(p *config.Policy) bool { return p.Classification.LLM.Enabled }

// mayAskModel: the model is asked, in the self-test only if it is part of it (C263).
func (d *Daemon) mayAskModel() bool {
	return llmEnabled(d.cfg.Policy) && (d.run.asOf == nil || d.run.evalModel)
}

// SameSender reports whether two names mean the same sender: the same words without legal forms,
// or one is contained in the other ("Muster" and "Muster Energie AG").
func SameSender(a, b string) bool {
	x, y := senderKeyOf(a), senderKeyOf(b)
	return x != "" && y != "" && (containsWord(x, y) || containsWord(y, x))
}
