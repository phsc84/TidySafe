package main

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/llm"
	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/rules"
)

const evalUsage = "tidysafe eval --testset DIR [--model NAME] [--thinking on|off] [--max-tokens N] [--rules FILE] [--json OUT] [--policy PATH] | tidysafe eval --archive [--from YEAR] [--llm] [--sample N] [--list] [--json OUT] [--policy PATH]"

// evalLabel is one line of DIR/labels.yaml: the right answer for a document. Category "unknown"
// marks a document that fits none.
type evalLabel struct {
	File     string `yaml:"file"` // below DIR, or absolute
	Category string `yaml:"category"`
	Issuer   string `yaml:"issuer"`
	Date     string `yaml:"date"`
}

// evalReport is what `tidysafe eval` measures (§23.7). It names no document.
type evalReport struct {
	Model         llm.ModelInfo             `json:"model"`
	Thinking      bool                      `json:"thinking"`
	MaxTokens     int                       `json:"max_tokens"`
	PromptSHA256  string                    `json:"prompt_sha256"`
	PolicySHA256  string                    `json:"policy_sha256"`
	Documents     int                       `json:"documents"`
	NotReadable   int                       `json:"not_readable"`
	ByRule        int                       `json:"by_rule"`    // decided by a rule, the model was not asked
	RuleWrong     int                       `json:"rule_wrong"` // of them with a wrong category
	Asked         int                       `json:"asked"`
	Valid         int                       `json:"valid"` // usable answers, after the one retry
	Timeouts      int                       `json:"timeouts"`
	CategoryRight int                       `json:"category_right"`
	Confusion     map[string]map[string]int `json:"confusion"` // right category → answer
	UnknownTotal  int                       `json:"unknown_total"`
	UnknownRight  int                       `json:"unknown_right"`
	IssuerTotal   int                       `json:"issuer_total"`
	IssuerRight   int                       `json:"issuer_right"`
	IssuerPrinted int                       `json:"issuer_grounded"`
	DateTotal     int                       `json:"date_total"`
	DateRight     int                       `json:"date_right"`
	WouldAutoFile int                       `json:"would_auto_file"` // confidence and grounding as in §10.7
	Critical      int                       `json:"critical_silent_errors"`
	Minor         int                       `json:"minor_silent_errors"`
	// Margins: right and wrong categories by measured confidence (C126), in the ranges of marginRanges.
	Margins [][2]int `json:"margins"`
	P50MS   int64    `json:"p50_ms"`
	P95MS   int64    `json:"p95_ms"`
	wrong   []string // only printed with --list
}

// evalOptions are the options of tidysafe eval.
type evalOptions struct {
	policy, testset, model, thinking, rules, json string
	maxTokens, from, sample                       int
	list, archive, llm                            bool
}

// cmdEval measures the rules and the language model on labeled documents (§23.7, §23.8). It reads
// the documents, changes nothing and does not need the daemon. The archive match is not part of it:
// the labeled documents are usually the archive itself.
func cmdEval(args []string, stdout, stderr io.Writer) int {
	o, err := parseEval(args, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "tidysafe eval: %v\n", err)
		return usageErr(stderr, evalUsage)
	}
	if o.archive {
		return cmdEvalArchive(o, stdout, stderr)
	}
	if err := evalTestset(o, stdout, stderr); err != nil {
		fmt.Fprintf(stderr, "tidysafe eval: %v\n", err)
		return exitError
	}
	return exitOK
}

// parseEval reads the options and says which do not go together.
func parseEval(args []string, stderr io.Writer) (o evalOptions, err error) {
	fl, policy := newFlags("eval", stderr)
	fl.SetOutput(io.Discard)
	fl.StringVar(&o.testset, "testset", "", "folder with labels.yaml")
	fl.StringVar(&o.model, "model", "", "model instead of the one in the policy")
	fl.StringVar(&o.thinking, "thinking", "", "on or off")
	fl.IntVar(&o.maxTokens, "max-tokens", 0, "instead of classification.llm.max_tokens")
	fl.StringVar(&o.rules, "rules", "", "rules.yaml to apply first")
	fl.StringVar(&o.json, "json", "", "write the report as JSON")
	fl.BoolVar(&o.list, "list", false, "name the documents with a wrong category; with --archive those that are not right")
	fl.BoolVar(&o.archive, "archive", false, "decide the archived documents again, knowing only older ones")
	fl.IntVar(&o.from, "from", 0, "with --archive: documents of this year and later")
	fl.BoolVar(&o.llm, "llm", false, "with --archive: ask the language model too")
	fl.IntVar(&o.sample, "sample", 0, "with --archive: only every N-th document")
	if err := fl.Parse(args); err != nil {
		return o, err
	}
	o.policy = *policy
	switch {
	case fl.NArg() != 0:
		return o, fmt.Errorf("unexpected arguments %v", fl.Args())
	case o.archive:
		return o, o.checkArchive()
	case o.from != 0 || o.llm || o.sample != 0:
		return o, errors.New("--from, --llm and --sample belong to --archive")
	case o.testset == "":
		return o, errors.New("--testset is required")
	case o.thinking != "" && o.thinking != "on" && o.thinking != "off":
		return o, errors.New("--thinking must be on or off")
	case o.maxTokens < 0:
		return o, errors.New("--max-tokens must not be negative")
	}
	return o, nil
}

// checkArchive says which options do not go with --archive.
func (o evalOptions) checkArchive() error {
	if o.testset != "" || o.model != "" || o.thinking != "" || o.maxTokens != 0 || o.rules != "" || o.from < 0 || o.sample < 0 {
		return errors.New("--archive takes only --from, --llm, --sample, --list and --json")
	}
	return nil
}

// evalTestset asks the rules and the model for the documents of a test set and prints the report.
func evalTestset(o evalOptions, stdout, stderr io.Writer) error {
	l, err := config.Load(o.policy)
	if err != nil {
		return err
	}
	p := l.Policy
	lc := &p.Classification.LLM
	if o.model != "" {
		lc.Model, lc.ModelDigest = o.model, ""
	}
	if o.thinking != "" {
		lc.DisableThinking = o.thinking == "off"
	}
	if o.maxTokens > 0 {
		lc.MaxTokens = o.maxTokens
	}
	labels, err := readLabels(o.testset, p)
	if err != nil {
		return err
	}
	rs, err := evalRules(o.rules, p)
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	prov, err := llm.New(llm.Config{Provider: lc.Provider, Endpoint: lc.Endpoint, Model: lc.Model, ModelDigest: lc.ModelDigest,
		DisableThinking: lc.DisableThinking, Timeout: lc.Timeout.D()})
	if err != nil {
		return err
	}
	info, err := prov.Info(ctx)
	if err != nil {
		return err
	}
	c := &llm.Classifier{Provider: prov, Model: info, Temperature: lc.Temperature, Seed: lc.Seed, NumCtx: lc.NumCtx, MaxTokens: lc.MaxTokens, MaxInputChars: lc.MaxInputChars}
	texts, err := newTextReader(p, o.testset)
	if err != nil {
		return err
	}
	defer os.RemoveAll(texts.work)
	r := evalReport{Model: info, Thinking: !lc.DisableThinking, MaxTokens: lc.MaxTokens, PromptSHA256: llm.PromptSHA256, PolicySHA256: l.SHA256,
		Documents: len(labels), Confusion: map[string]map[string]int{}}
	if err := r.run(ctx, p, rs, c, texts.read, labels, time.Now(), stderr); err != nil {
		return err
	}
	r.print(stdout)
	if o.list {
		for _, w := range r.wrong {
			fmt.Fprintln(stdout, "wrong: "+w)
		}
	}
	if o.json != "" {
		b, _ := json.MarshalIndent(r, "", "  ")
		return os.WriteFile(o.json, append(b, '\n'), 0o600)
	}
	return nil
}

// evalRules reads the rules to apply first; nil without a file.
func evalRules(file string, p *config.Policy) (*rules.Compiled, error) {
	if file == "" {
		return nil, nil
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for id := range p.Categories {
		known[id] = true
	}
	return rules.Parse(b, known)
}

func readLabels(dir string, p *config.Policy) ([]evalLabel, error) {
	b, err := os.ReadFile(filepath.Join(dir, "labels.yaml"))
	if err != nil {
		return nil, err
	}
	var out []evalLabel
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(true)
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("labels.yaml: %w", err)
	}
	for i := range out {
		e := &out[i]
		if _, ok := p.Categories[e.Category]; !ok && e.Category != "unknown" {
			return nil, fmt.Errorf("labels.yaml, entry %d: no category %q in the policy", i+1, e.Category)
		}
		if e.Date != "" {
			if _, err := dates.Parse(e.Date); err != nil {
				return nil, fmt.Errorf("labels.yaml, entry %d: date %q is not YYYY-MM-DD or YYYY-MM", i+1, e.Date)
			}
		}
		if !filepath.IsAbs(e.File) {
			e.File = filepath.Join(dir, e.File)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("labels.yaml has no entries")
	}
	return out, nil
}

// textReader extracts the documents like the daemon does and keeps the texts in DIR/.texts, so that
// several models can be compared without reading everything again.
type textReader struct {
	x           *extract.Extractor
	cache, work string
}

func newTextReader(p *config.Policy, dir string) (*textReader, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if real, err := filepath.EvalSymlinks(self); err == nil {
		self = real
	}
	work, err := os.MkdirTemp("", "tidysafe-eval-")
	if err != nil {
		return nil, err
	}
	if real, err := filepath.EvalSymlinks(work); err == nil {
		work = real
	}
	timeout := p.Extraction.Timeout.D()
	return &textReader{cache: filepath.Join(dir, ".texts"), work: work, x: &extract.Extractor{
		Runner: &extract.Runner{Self: self, Timeout: timeout, CPUSeconds: int(timeout.Seconds()), FileSizeBytes: extract.ToolFileSize},
		Opts:   pipeline.ExtractOptions(p)}}, nil
}

func (t *textReader) read(ctx context.Context, path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	id := hex.EncodeToString(sum[:])
	if f, err := os.Open(filepath.Join(t.cache, id+".txt.gz")); err == nil {
		defer f.Close()
		if zr, err := gzip.NewReader(f); err == nil {
			if text, err := io.ReadAll(zr); err == nil {
				return string(text), nil
			}
		}
	}
	ftype := extract.DetectType(b[:min(len(b), 16)])
	if ftype == "" {
		return "", errors.New("type not supported")
	}
	work, err := os.MkdirTemp(t.work, "doc-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	src := "src." + ftype.Ext()
	if err := os.WriteFile(filepath.Join(work, src), b, 0o600); err != nil {
		return "", err
	}
	facts, err := t.x.Extract(ctx, work, src, ftype)
	if err != nil {
		return "", err
	}
	return facts.Text, extract.CacheText(t.cache, id, facts.Text)
}

// run asks for every document what the pipeline would ask (§10.6), and compares.
func (r *evalReport) run(ctx context.Context, p *config.Policy, rs *rules.Compiled, c pipeline.Proposer, read func(context.Context, string) (string, error),
	labels []evalLabel, now time.Time, progress io.Writer) error {
	w := dates.Window{Today: dates.FromTime(now.In(p.Location)), PastYears: p.Extraction.DateWindow.PastYears, FutureDays: p.Extraction.DateWindow.FutureDays}
	var took []time.Duration
	failed := 0 // without an answer, one after the other
	for i, l := range labels {
		if i > 0 && i%10 == 0 {
			fmt.Fprintf(progress, "%d of %d\n", i, len(labels))
		}
		text, err := read(ctx, l.File)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			r.NotReadable++
			continue
		}
		if rs != nil && r.decidedByRule(p, rs, l, text) {
			continue
		}
		r.Asked++
		start := time.Now()
		ans, err := c.Propose(ctx, llm.Input{Categories: pipeline.LLMCategories(p), Today: w.Today.String(), Text: text})
		if errors.Is(err, llm.ErrTimeout) && ctx.Err() == nil { // no answer, but the server works
			r.Timeouts++
			if failed++; failed >= 5 {
				return fmt.Errorf("%d documents in a row without an answer: %w", failed, err)
			}
			ans.Duration = time.Since(start)
		} else if errors.Is(err, llm.ErrUnavailable) {
			return err
		} else {
			failed = 0
		}
		took = append(took, ans.Duration)
		right := r.countCategory(l, ans, err)
		if err == nil {
			r.countValues(p, l, text, ans.Output, w, right)
		}
	}
	sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
	if n := len(took); n > 0 {
		r.P50MS, r.P95MS = took[n/2].Milliseconds(), took[min(n*95/100, n-1)].Milliseconds()
	}
	return nil
}

// decidedByRule reports whether a rule decides the document, and counts it.
func (r *evalReport) decidedByRule(p *config.Policy, rs *rules.Compiled, l evalLabel, text string) bool {
	res := rs.Evaluate(rules.Doc{Text: text, TextHead: extract.TextHead(text, p.Extraction.TextHeadChars), Filename: filepath.Base(l.File), IBANs: extract.IBANs(text)})
	if res.Winner == nil {
		return false
	}
	r.ByRule++
	if res.Winner.Set.Category != l.Category {
		r.RuleWrong++
		r.wrong = append(r.wrong, filepath.Base(l.File)+": "+res.Winner.ID)
	}
	return true
}

// countCategory compares the category of the answer; err: there was no usable one.
func (r *evalReport) countCategory(l evalLabel, ans llm.Result, err error) (right bool) {
	got := ans.Output.Category
	if err != nil {
		got = "(no answer)"
	} else {
		r.Valid++
	}
	if r.Confusion[l.Category] == nil {
		r.Confusion[l.Category] = map[string]int{}
	}
	r.Confusion[l.Category][got]++
	right = got == l.Category
	if err == nil && ans.MarginPM >= 0 {
		r.addMargin(ans.MarginPM, right)
	}
	if right {
		r.CategoryRight++
	} else {
		r.wrong = append(r.wrong, filepath.Base(l.File)+": "+got)
	}
	if l.Category == "unknown" {
		r.UnknownTotal++
		if right {
			r.UnknownRight++
		}
	}
	return right
}

// countValues compares sender and date, and counts what would be filed without the user. right: the
// category is right.
func (r *evalReport) countValues(p *config.Policy, l evalLabel, text string, out llm.Output, w dates.Window, right bool) {
	g, _, grounded := pipeline.GroundLLM(p, text, out, w)
	if g.Proposal.Issuer != "" {
		r.IssuerPrinted++
	}
	issuerRight := l.Issuer == "" || pipeline.SameSender(l.Issuer, g.Proposal.Issuer)
	if l.Issuer != "" {
		r.IssuerTotal++
		if issuerRight {
			r.IssuerRight++
		}
	}
	date, src, ambiguous := decide.ResolveDate(nil, dates.Generic(text, w, p.Categories[out.Category].Template == "statement"))
	if src == "" && !ambiguous && g.Date != nil {
		date, src = *g.Date, decide.DateFromLLM
	}
	dateRight := l.Date == "" || src != "" && date.String() == l.Date
	if l.Date != "" {
		r.DateTotal++
		if dateRight {
			r.DateRight++
		}
	}
	// What the auto-file gate would let through, if it were open for every category.
	if grounded && src != "" && out.Category != "unknown" && float64(out.ConfidencePM) >= p.Classification.LLM.AutoFile.MinConfidence*1000 {
		r.WouldAutoFile++
		switch {
		case !right || !dateRight:
			r.Critical++
		case !issuerRight:
			r.Minor++
		}
	}
}

// marginRanges are the lower ends in per mille.
var marginRanges = []int{0, 250, 500, 750, 900, 990, 999}

func (r *evalReport) addMargin(pm int, right bool) {
	if r.Margins == nil {
		r.Margins = make([][2]int, len(marginRanges))
	}
	i := len(marginRanges) - 1
	for i > 0 && pm < marginRanges[i] {
		i--
	}
	if right {
		r.Margins[i][0]++
	} else {
		r.Margins[i][1]++
	}
}

func (r *evalReport) print(w io.Writer) {
	rate := func(n, of int) string {
		if of == 0 {
			return "–"
		}
		return fmt.Sprintf("%d of %d (%.0f %%)", n, of, 100*float64(n)/float64(of))
	}
	fmt.Fprintf(w, "model         %s %s, thinking %v, max_tokens %d\n", r.Model.Model, strings.TrimPrefix(r.Model.Digest, "sha256:")[:min(12, len(strings.TrimPrefix(r.Model.Digest, "sha256:")))], r.Thinking, r.MaxTokens)
	fmt.Fprintf(w, "documents     %d, not readable %d\n", r.Documents, r.NotReadable)
	if r.ByRule > 0 {
		fmt.Fprintf(w, "by rule       %d, wrong %d\n", r.ByRule, r.RuleWrong)
	}
	fmt.Fprintf(w, "valid answers %s, timeouts %d\ncategory      %s\nunknown       %s\nsender        %s, printed in the document %s\ndate          %s\n",
		rate(r.Valid, r.Asked), r.Timeouts, rate(r.CategoryRight, r.Asked), rate(r.UnknownRight, r.UnknownTotal), rate(r.IssuerRight, r.IssuerTotal), rate(r.IssuerPrinted, r.Valid), rate(r.DateRight, r.DateTotal))
	fmt.Fprintf(w, "auto-file     %d would pass the gate, critical errors %d, minor %d\ntime          median %.1f s, p95 %.1f s\n",
		r.WouldAutoFile, r.Critical, r.Minor, float64(r.P50MS)/1000, float64(r.P95MS)/1000)
	for i, n := range r.Margins {
		if i == 0 {
			fmt.Fprintln(w, "margin        right  wrong")
		}
		from, to := marginRanges[i], 1000
		if i+1 < len(marginRanges) {
			to = marginRanges[i+1] - 1
		}
		fmt.Fprintf(w, "  %4d–%-4d   %5d  %5d\n", from, to, n[0], n[1])
	}
	var cats []string
	for c := range r.Confusion {
		cats = append(cats, c)
	}
	sort.Strings(cats)
	for _, c := range cats {
		var parts []string
		for got, n := range r.Confusion[c] {
			parts = append(parts, fmt.Sprintf("%s %d", got, n))
		}
		sort.Strings(parts)
		fmt.Fprintf(w, "  %-16s → %s\n", c, strings.Join(parts, ", "))
	}
}
