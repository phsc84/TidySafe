package pipeline

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/fsx"
	"github.com/phsc84/tidysafe/internal/grounding"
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

const llmWaitMax = 30 * time.Minute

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
	if question := strings.Join([]string{f.PolicySHA256, f.Provider, f.Model, f.ModelDigest, f.PromptSHA256}, "|"); d.run.answersFor != question {
		d.run.answers, d.run.answersFor = map[string]llmAnswer{}, question
	}
	key := fileID + "|" + strings.Join(in.SenderCategories, ",")
	if a, ok := d.run.answers[key]; ok {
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
	trial := d.run.trial
	for {
		select {
		case a := <-done:
			if a.err == nil || errors.Is(a.err, llm.ErrInvalidOutput) || errors.Is(a.err, llm.ErrContextOverflow) {
				d.run.answers[key] = a
			}
			return a.res, a.err
		case jb := <-d.quick:
			d.run.trial = false // their events count
			d.runJob(jb)
			d.run.trial = trial
		}
	}
}

// classifyLLM asks the model, checks its answer (§10.5) and journals classification.
func (d *Daemon) classifyLLM(fileID, name string, f extract.Facts, hint *senderHint, w dates.Window) *decide.LLM {
	p := d.cfg.Policy
	in := llm.Input{Today: w.Today.String(), Text: f.Text}
	var words []string // category names are no senders
	for id, c := range p.Categories {
		in.Categories = append(in.Categories, llm.Category{ID: id, Label: c.Label, Description: c.Description, Precedence: c.Precedence})
		words = append(words, id, c.Label)
	}
	sort.Slice(in.Categories, func(i, j int) bool {
		a, b := in.Categories[i], in.Categories[j]
		return a.Precedence < b.Precedence || a.Precedence == b.Precedence && a.ID < b.ID
	})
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
	out := &decide.LLM{Proposal: decide.Proposal{Method: "llm", ConfidencePM: o.ConfidencePM}}
	pr := &out.Proposal
	if o.Category != "unknown" {
		pr.Category = o.Category
	}
	checks := map[string]any{"issuer": grounding.Issuer(f.Text, o.Issuer, words...)}
	allGrounded := checks["issuer"].(bool)
	var known []reference
	switch {
	case hint != nil: // the archive knows the sender; only the category was open
		pr.Issuer, pr.IssuerText, known = hint.issuer, hint.issuerText, hint.refs
	case checks["issuer"].(bool):
		pr.Issuer, pr.IssuerText = o.Issuer, foldCase.String(o.Issuer)
		if label, refs := d.knownSender(fileID, o.Issuer); label != "" {
			pr.Issuer, known = label, refs
		}
	case o.Issuer != "":
		pr.Issuers = []string{o.Issuer}
	}
	if o.DocumentDate != "" {
		date, err := parseDate(o.DocumentDate)
		ok := err == nil && w.Contains(date) && grounding.Date(f.Text, date, w)
		if checks["date"] = ok; ok {
			out.Date = &date
		}
		allGrounded = allGrounded && ok
	}
	if o.Amount != nil {
		ok := grounding.Amount(f.Text, o.Amount.Value)
		checks["amount"] = ok
		allGrounded = allGrounded && ok
	}
	schemeRef := ""
	if p.Categories[pr.Category].SeparateBy != "" {
		s := d.ownScheme(pr.Category, fileID)
		pr.DirPattern, pr.NamePattern, schemeRef = s.Dir, s.Name, s.Ref
	} else {
		for _, r := range known { // the sender's latest document of this category
			if r.category == pr.Category {
				pr.DirPattern, pr.NamePattern, schemeRef = r.dirPattern, r.namePattern, r.fileID
				break
			}
		}
	}
	out.Auto = allGrounded && d.autoFile(pr)
	senderCategories := in.SenderCategories
	if senderCategories == nil {
		senderCategories = []string{}
	}
	if _, err := d.runEvent("classification", fileID, map[string]any{"original_name": name, "method": "llm", "matched_rules": []string{},
		"shadowed_rules": []string{}, "rule_id": "", "category": pr.Category, "issuer": pr.Issuer, "fingerprint": d.fingerprint,
		"model": res.Model.Model, "model_digest": res.Model.Digest, "prompt_sha256": res.PromptSHA256, "confidence_pm": o.ConfidencePM,
		"grounding": checks, "doc_type": o.DocType, "issuer_read": o.Issuer, "date_read": o.DocumentDate, "duration_ms": res.Duration.Milliseconds(),
		"sender_categories": senderCategories, "dir_pattern": pr.DirPattern, "name_pattern": pr.NamePattern, "scheme_ref": schemeRef}); err != nil {
		return &decide.LLM{Fail: decide.ReasonLLMUnavailable} // the journal failed: halted
	}
	return out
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
	var n int
	d.ix.DB().QueryRow(`SELECT count FROM approvals WHERE issuer_cf = ? AND category = ?`, foldCase.String(p.Issuer), p.Category).Scan(&n)
	return allowed && n >= af.MinPriorApprovals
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

// decisionState changes when a document could be decided differently without the model.
func (d *Daemon) decisionState() string {
	var refs string
	d.ix.DB().QueryRow(`SELECT value FROM meta WHERE key = 'refs_version'`).Scan(&refs)
	return d.fingerprint + "|" + refs
}

// waitForLLM remembers that a document waits for the model server. It is tried again after growing
// pauses, if the server is back or if rules or references have changed meanwhile.
func (d *Daemon) waitForLLM(e scan.Entry) {
	w := d.run.llmWait[e.Name]
	if w == nil || w.identity != e.Info.Identity {
		w = &llmWait{identity: e.Info.Identity}
		d.run.llmWait[e.Name] = w
	}
	w.state, w.next = d.decisionState(), d.clk.Now().Add(min(time.Minute<<min(w.tries, 5), llmWaitMax))
	w.tries++
}

func (d *Daemon) waitsForLLM(e scan.Entry) bool {
	w := d.run.llmWait[e.Name]
	if w == nil || w.identity != e.Info.Identity {
		return false
	}
	h := d.health[compLLM]
	return d.clk.Now().Before(w.next) || h.known && !h.ok && w.state == d.decisionState()
}

// llmEnabled: the model may be asked.
func llmEnabled(p *config.Policy) bool { return p.Classification.LLM.Enabled }
