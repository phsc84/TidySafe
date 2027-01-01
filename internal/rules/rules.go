// Package rules is the explicit rule engine (SPEC §7.2, §7.3, §10.1). It is pure (§5.1): it
// parses bytes and evaluates already extracted, normalized facts.
package rules

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"

	"github.com/phsc84/tidysafe/internal/yamltext"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// Limits of §7.2.
const (
	MaxRules      = 1000
	MaxNodes      = 32
	MaxDepth      = 4
	MaxRegexBytes = 512
	MaxAnyItems   = 50
	MaxItemChars  = 200
	MaxNoteChars  = 200
	MaxPriority   = 10000
	dateRoundTrip = "2.1.2006"
)

// ErrInvalid marks a rules file that failed parsing or validation.
var ErrInvalid = errors.New("rules: invalid rules file")

// ValidationError lists every problem.
type ValidationError struct{ Problems []string }

func (e *ValidationError) Error() string {
	return ErrInvalid.Error() + ":\n  - " + strings.Join(e.Problems, "\n  - ")
}
func (e *ValidationError) Unwrap() error { return ErrInvalid }

// Fields and operators (§7.2).
var (
	stringFields = map[string]bool{"text": true, "text_head": true, "filename": true, "qr_iban": true, "qr_creditor": true}
	operators    = map[string]bool{"contains": true, "contains_any": true, "equals": true, "regex": true}
	ruleIDRE     = regexp.MustCompile(`^r-\d{4,}$`)
	issuerRE     = regexp.MustCompile(`^[\p{L}\p{N} ._&+'’-]{1,40}$`) // §7.3 (2)
	fold         = cases.Fold()
)

// File is a parsed rules.yaml.
type File struct {
	Version int    `yaml:"version"`
	Rules   []Rule `yaml:"rules"`
}

// Rule is one rule (§7.2).
type Rule struct {
	ID       string    `yaml:"id"`
	Enabled  *bool     `yaml:"enabled"`
	Priority *int      `yaml:"priority"`
	Match    *Node     `yaml:"match"`
	Set      Set       `yaml:"set"`
	Date     *DateSpec `yaml:"date"`
	Meta     Meta      `yaml:"meta"`
}

// Set is what a matching rule decides.
type Set struct {
	Category string `yaml:"category"`
	Issuer   string `yaml:"issuer"`
}

// DateSpec extracts the rule date (§10.1).
type DateSpec struct {
	Regex  string `yaml:"regex"`
	Format string `yaml:"format"`
	re     *regexp.Regexp
}

// Meta records where a rule came from.
type Meta struct {
	CreatedAt string `yaml:"created_at"`
	CreatedBy string `yaml:"created_by"`
	Origin    string `yaml:"origin"`
	Note      string `yaml:"note"`
}

// Node is a match expression: all / any / not, or a leaf (field + one operator).
type Node struct {
	All   []*Node
	Any   []*Node
	Not   *Node
	Field string
	Op    string
	Value []string // one value for contains/equals/regex, the list for contains_any

	folded []string       // casefold(N(value)) for string comparisons
	ibans  []string       // normalized IBAN values
	re     *regexp.Regexp // compiled regex
}

// UnmarshalYAML decodes a node strictly: exactly one of all/any/not, or field plus exactly one
// operator.
func (n *Node) UnmarshalYAML(v *yaml.Node) error {
	if v.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: a match node must be a mapping", v.Line)
	}
	keys := map[string]*yaml.Node{}
	for i := 0; i+1 < len(v.Content); i += 2 {
		k := v.Content[i].Value
		if _, dup := keys[k]; dup {
			return fmt.Errorf("line %d: duplicate key %q", v.Content[i].Line, k)
		}
		keys[k] = v.Content[i+1]
	}
	switch {
	case keys["all"] != nil || keys["any"] != nil || keys["not"] != nil:
		if len(keys) != 1 {
			return fmt.Errorf("line %d: all/any/not must stand alone", v.Line)
		}
		if c := keys["all"]; c != nil {
			return c.Decode(&n.All)
		}
		if c := keys["any"]; c != nil {
			return c.Decode(&n.Any)
		}
		n.Not = &Node{}
		return keys["not"].Decode(n.Not)
	case keys["field"] != nil:
		if len(keys) != 2 {
			return fmt.Errorf("line %d: a leaf has a field and exactly one operator", v.Line)
		}
		if err := keys["field"].Decode(&n.Field); err != nil {
			return err
		}
		for k, val := range keys {
			if k == "field" {
				continue
			}
			if !operators[k] {
				return fmt.Errorf("line %d: unknown operator %q", val.Line, k)
			}
			n.Op = k
			if k == "contains_any" {
				return val.Decode(&n.Value)
			}
			var s string
			if err := val.Decode(&s); err != nil {
				return fmt.Errorf("line %d: %s needs a string", val.Line, k)
			}
			n.Value = []string{s}
		}
		return nil
	}
	return fmt.Errorf("line %d: a match node needs all, any, not or field", v.Line)
}

// Compiled is a validated rules file ready for evaluation.
type Compiled struct {
	File   File
	byPrio []*Rule // enabled rules, (priority asc, id asc)
}

// Parse decodes and validates rules.yaml against the policy's category IDs (§7.3 1–2). New-rule
// checks (origin, impact) and the append check (§14.3, §14.4) belong to rule creation (M3).
func Parse(data []byte, categories map[string]bool) (*Compiled, error) {
	var f File
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, &ValidationError{Problems: []string{"the rules file is empty"}}
		}
		var problems []string
		for _, t := range yamltext.Problems(err) {
			problems = append(problems, plainYAML(t))
		}
		return nil, &ValidationError{Problems: problems}
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, &ValidationError{Problems: []string{"the rules file must be a single YAML document"}}
	}
	var p []string
	if f.Version != 1 {
		p = append(p, fmt.Sprintf("version must be 1, got %d", f.Version))
	}
	if len(f.Rules) > MaxRules {
		p = append(p, fmt.Sprintf("%d rules, at most %d", len(f.Rules), MaxRules))
	}
	seen := map[string]bool{}
	c := &Compiled{File: f}
	for i := range f.Rules {
		r := &c.File.Rules[i]
		key := fmt.Sprintf("rules[%d] (%s): ", i, r.ID)
		for _, e := range compileRule(r, categories, seen) {
			p = append(p, key+e)
		}
	}
	if len(p) > 0 {
		return nil, &ValidationError{Problems: p}
	}
	for i := range c.File.Rules {
		if r := &c.File.Rules[i]; *r.Enabled {
			c.byPrio = append(c.byPrio, r)
		}
	}
	sort.SliceStable(c.byPrio, func(i, j int) bool {
		a, b := c.byPrio[i], c.byPrio[j]
		if *a.Priority != *b.Priority {
			return *a.Priority < *b.Priority
		}
		return a.ID < b.ID
	})
	return c, nil
}

// compileRule prepares one rule for evaluation and returns what is wrong with it; seen
// holds the IDs of the rules before it.
func compileRule(r *Rule, categories, seen map[string]bool) (p []string) {
	add := func(format string, a ...any) { p = append(p, fmt.Sprintf(format, a...)) }
	if !ruleIDRE.MatchString(r.ID) {
		add("id must match %s", ruleIDRE)
	}
	if seen[r.ID] {
		add("duplicate id")
	}
	seen[r.ID] = true
	if r.Enabled == nil {
		add("enabled is required (true or false)")
	}
	if r.Priority == nil || *r.Priority < 0 || *r.Priority > MaxPriority {
		add("priority is required, 0–%d", MaxPriority)
	}
	if !categories[r.Set.Category] {
		add("set.category %q is not a category of the policy", r.Set.Category)
	}
	if !issuerRE.MatchString(r.Set.Issuer) {
		add("set.issuer %q must match %s", r.Set.Issuer, issuerRE)
	}
	if r.Match == nil {
		add("match is required")
	} else {
		nodes := 0
		for _, e := range compileNode(r.Match, 1, &nodes) {
			add("match: %s", e)
		}
		if nodes > MaxNodes {
			add("match has %d nodes, at most %d", nodes, MaxNodes)
		}
	}
	if r.Date != nil {
		if err := compileDate(r.Date); err != nil {
			add("date: %v", err)
		}
	}
	if r.Meta.CreatedAt != "" {
		if _, err := time.Parse(time.RFC3339, r.Meta.CreatedAt); err != nil {
			add("meta.created_at must be RFC 3339")
		}
	}
	if cb := r.Meta.CreatedBy; cb != "" && cb != "review" && cb != "manual" {
		add("meta.created_by must be review or manual")
	}
	if utf8.RuneCountInString(r.Meta.Note) > MaxNoteChars {
		add("meta.note longer than %d", MaxNoteChars)
	}
	return p
}

func normFold(s string) string { return fold.String(norm.NFC.String(collapse(s))) }

// collapse applies the whitespace part of N(s) (§9.4) to rule values.
func collapse(s string) string { return strings.Join(strings.Fields(s), " ") }

func normIBAN(s string) string { return strings.ToUpper(strings.ReplaceAll(s, " ", "")) }

// compileNode prepares a node of a match and those below it, counts them, and returns what is
// wrong with them.
func compileNode(n *Node, depth int, count *int) []string {
	if n == nil {
		return []string{"empty match node"} // e.g. "all: [ - ]" (found by FuzzParse)
	}
	*count++
	if depth > MaxDepth {
		return []string{fmt.Sprintf("deeper than %d levels", MaxDepth)}
	}
	switch {
	case n.All != nil || n.Any != nil:
		kids := n.All
		if n.Any != nil {
			kids = n.Any
		}
		var errs []string
		if len(kids) == 0 {
			errs = append(errs, "all/any needs at least one node")
		}
		for _, k := range kids {
			errs = append(errs, compileNode(k, depth+1, count)...)
		}
		return errs
	case n.Not != nil:
		return compileNode(n.Not, depth+1, count)
	}
	return compileCondition(n)
}

// compileCondition prepares a node that compares a field with values.
func compileCondition(n *Node) (errs []string) {
	if n.Field != "ibans" && !stringFields[n.Field] {
		return append(errs, fmt.Sprintf("unknown field %q", n.Field))
	}
	if len(n.Value) == 0 {
		return append(errs, fmt.Sprintf("%s: empty value", n.Op))
	}
	if n.Op == "contains_any" && len(n.Value) > MaxAnyItems {
		errs = append(errs, fmt.Sprintf("contains_any has %d items, at most %d", len(n.Value), MaxAnyItems))
	}
	for _, v := range n.Value {
		if utf8.RuneCountInString(v) > MaxItemChars || strings.TrimSpace(v) == "" {
			errs = append(errs, fmt.Sprintf("value %q must have 1–%d characters", v, MaxItemChars))
		}
	}
	switch {
	case n.Field == "ibans" && (n.Op == "equals" || n.Op == "regex"):
		errs = append(errs, fmt.Sprintf("%s is not allowed on ibans", n.Op))
	case n.Field == "ibans":
		for _, v := range n.Value {
			n.ibans = append(n.ibans, normIBAN(v))
		}
	case n.Op == "regex":
		if len(n.Value[0]) > MaxRegexBytes {
			return append(errs, fmt.Sprintf("regex longer than %d bytes", MaxRegexBytes))
		}
		re, err := regexp.Compile(n.Value[0])
		if err != nil {
			return append(errs, fmt.Sprintf("regex: %v", err))
		}
		n.re = re
	default:
		for _, v := range n.Value {
			n.folded = append(n.folded, normFold(v))
		}
	}
	return errs
}

func compileDate(d *DateSpec) error {
	if len(d.Regex) > MaxRegexBytes {
		return fmt.Errorf("regex longer than %d bytes", MaxRegexBytes)
	}
	re, err := regexp.Compile(d.Regex)
	if err != nil {
		return err
	}
	if re.NumSubexp() != 1 {
		return fmt.Errorf("regex must have exactly 1 capture group, has %d", re.NumSubexp())
	}
	ref := time.Date(2006, 1, 2, 0, 0, 0, 0, time.UTC)
	if d.monthOnly() {
		ref = ref.AddDate(0, 0, -1) // parsed without a day: the first
	}
	got, err := time.Parse(d.Format, ref.Format(d.Format))
	if d.Format == "" || err != nil || !got.Equal(ref) {
		return fmt.Errorf("format %q does not round-trip %s", d.Format, dateRoundTrip)
	}
	d.re = re
	return nil
}

// monthOnly reports whether the format has no day (C133): two days of a month look the same.
func (d *DateSpec) monthOnly() bool {
	return time.Date(2006, 1, 2, 0, 0, 0, 0, time.UTC).Format(d.Format) == time.Date(2006, 1, 17, 0, 0, 0, 0, time.UTC).Format(d.Format)
}

// ValidIssuer reports whether s is a valid issuer label (§7.3 (2)); the review form uses the
// same rule (§14.1).
func ValidIssuer(s string) bool { return issuerRE.MatchString(s) }

// String describes a match expression in words, for the rules page (§18.6.6):
// `text contains "a" and (qr_iban equals "b" or not filename matches "c")`.
func (n *Node) String() string { return n.describe(false) }

func (n *Node) describe(nested bool) string {
	if n == nil {
		return ""
	}
	kids, word := n.All, " and "
	if n.Any != nil {
		kids, word = n.Any, " or "
	}
	switch {
	case kids != nil:
		parts := make([]string, len(kids))
		for i, k := range kids {
			parts[i] = k.describe(len(kids) > 1)
		}
		s := strings.Join(parts, word)
		if nested && len(kids) > 1 {
			s = "(" + s + ")"
		}
		return s
	case n.Not != nil:
		return "not " + n.Not.describe(true)
	}
	vals := make([]string, len(n.Value))
	for i, v := range n.Value {
		vals[i] = `"` + v + `"`
	}
	op := map[string]string{"contains_any": "contains any of", "regex": "matches"}[n.Op]
	if op == "" {
		op = n.Op
	}
	return n.Field + " " + op + " " + strings.Join(vals, ", ")
}
