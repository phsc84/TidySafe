package pipeline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/grounding"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/journal/event"
	"github.com/phsc84/tidysafe/internal/rules"
	"github.com/phsc84/tidysafe/internal/rulesrepo"
)

// Rules from a review item (M3.2, §14.2–§14.4). TidySafe proposes conditions from the document, the
// user ticks them and adds words; every draft is tried on the document itself and on the whole
// archive before it can be created. It moves nothing, so it works in dry run, too.

// Keys of proposed conditions. The app sends only the key back, never an IBAN.
const (
	CondIBAN   = "iban"
	CondSender = "sender"
	CondOwn    = "own"
	CondTerm   = "term:" // + the signal term of the category
)

const (
	defaultRulePriority = 100
	maxRulePhrases      = 5
	minRulePhrase       = 3
	maxRuleChanges      = 50 // shown
)

// RuleInput is what the user chose. An empty Use with Proposed takes the proposed conditions.
type RuleInput struct {
	Category, Issuer string
	Use              []string // keys of proposed conditions
	Phrases          []string // further words that must stand at the beginning of the document
	Priority         int
	Proposed         bool
}

// RuleCondition is a proposed condition.
type RuleCondition struct {
	Key   string
	Value string // as the document has it
	Used  bool
	leaf  rulesrepo.Leaf
}

// RuleChange is an archived document the new rule would treat differently.
type RuleChange struct{ FileID, Name, Category, Issuer string }

// RuleDraft is a draft with its checks (§14.3).
type RuleDraft struct {
	RuleInput
	Conditions []RuleCondition
	Suggested  bool // this sender sends documents of several kinds
	Errors     FieldErrors
	// Checks; only without Errors.
	Checked  bool
	Origin   string // "" if the rule decides this document, else why not
	DateOpen bool   // the document has no clear date: the rule cannot file it without the user
	Matches  int    // archived documents the rule would decide
	Changes  []RuleChange
	Changed  int // all of them, also those not shown
	ID       string
}

// DraftRule proposes a rule for a review item, or checks the one the user put together.
func (d *Daemon) DraftRule(ctx context.Context, reviewID string, in RuleInput) (RuleDraft, error) {
	v, err := d.submitTo(ctx, d.quick, func() (any, error) { // reads only
		dr, _, err := d.draftRule(reviewID, in)
		return dr, err
	})
	dr, _ := v.(RuleDraft)
	return dr, err
}

// CreateRule checks a draft again and puts it in force. accept: the user accepts the changes for
// archived documents (they are not moved).
func (d *Daemon) CreateRule(ctx context.Context, reviewID string, in RuleInput, accept bool, actorID string) (RuleDraft, error) {
	v, err := d.submit(ctx, func() (any, error) { return d.createRule(reviewID, in, accept, actorID) })
	dr, _ := v.(RuleDraft)
	return dr, err
}

// newRules is a rules file with the draft at its end.
type newRules struct {
	old, next []byte
	compiled  *rules.Compiled
	rule      rulesrepo.NewRule
}

func (d *Daemon) draftRule(reviewID string, in RuleInput) (RuleDraft, *newRules, error) {
	dr := RuleDraft{RuleInput: in, Errors: FieldErrors{}}
	it, err := d.loadItem(reviewID)
	if err != nil {
		return dr, nil, err
	}
	text := d.cachedText(it.fileID)
	if text == "" {
		return dr, nil, control.Errorf(control.CodeConflict, "this document has no text, so a rule cannot recognize it")
	}
	p := d.cfg.Policy
	if in.Proposed {
		d.proposeRule(&dr, it)
	}
	dr.Suggested = d.severalKinds(it.fileID)
	doc := rules.Doc{Text: text, TextHead: extract.TextHead(text, p.Extraction.TextHeadChars), Filename: it.originalName, IBANs: extract.IBANs(text)}
	dr.Conditions = d.ruleConditions(dr, doc, it.proposal)

	r := rulesrepo.NewRule{Category: dr.Category, Issuer: strings.TrimSpace(dr.Issuer), Origin: reviewID, Priority: dr.Priority,
		CreatedAt: d.clk.Now().UTC().Format(time.RFC3339), All: dr.conditionsInUse()}
	if _, ok := p.Categories[dr.Category]; !ok {
		dr.Errors["category"] = "choose a category"
	}
	checkIssuer(r.Issuer, dr.Errors)
	if len(r.All) == 0 {
		dr.Errors["conditions"] = "choose at least one condition, or enter words of the document"
	}
	if dr.Priority < 0 || dr.Priority > rules.MaxPriority {
		dr.Errors["priority"] = fmt.Sprintf("0–%d", rules.MaxPriority)
	}
	if len(dr.Errors) > 0 {
		return dr, nil, nil
	}

	nr, err := d.extendRules(r)
	if err != nil {
		return dr, nil, err
	}
	dr.Checked, dr.ID = true, nr.rule.ID
	if err := d.checkRule(&dr, nr.compiled, doc); err != nil {
		return dr, nil, err
	}
	return dr, nr, nil
}

// proposeRule fills in what the item says, for the first look; what the user entered stays.
func (d *Daemon) proposeRule(dr *RuleDraft, it *reviewItem) {
	in := dr.RuleInput
	d.row(`SELECT COALESCE(category, ''), COALESCE(issuer, '') FROM files WHERE file_id = ? AND status = 'archived'`, []any{it.fileID}, &dr.Category, &dr.Issuer)
	if pr := it.proposal; pr != nil && dr.Category == "" {
		dr.Category, dr.Issuer = pr.Category, pr.Issuer
	}
	if in.Category != "" {
		dr.Category = in.Category
	}
	if in.Issuer != "" {
		dr.Issuer = in.Issuer
	}
	dr.Priority = defaultRulePriority
}

// conditionsInUse are the conditions the rule gets: those chosen, and the phrases the user entered.
func (dr *RuleDraft) conditionsInUse() (all []rulesrepo.Leaf) {
	for i := range dr.Conditions {
		c := &dr.Conditions[i]
		if !dr.Proposed {
			c.Used = slices.Contains(dr.Use, c.Key)
		}
		if c.Used {
			all = append(all, c.leaf)
		}
	}
	for i, ph := range dr.Phrases {
		ph = extract.Normalize(ph)
		switch n := utf8.RuneCountInString(ph); {
		case ph == "":
			continue
		case n < minRulePhrase || n > rules.MaxItemChars:
			dr.Errors[fmt.Sprintf("phrase%d", i)] = fmt.Sprintf("%d–%d characters", minRulePhrase, rules.MaxItemChars)
		}
		all = append(all, rulesrepo.Leaf{Field: "text_head", Op: "contains", Value: ph})
	}
	return all
}

// severalKinds: the archive knows the sender with documents of several kinds, or this one is of
// another kind than usual (§14.2).
func (d *Daemon) severalKinds(fileID string) bool {
	return one[int](d, `SELECT COUNT(*) FROM events WHERE file_id = ? AND event = 'classification' AND
		(json_extract(data, '$.archive_signal_conflict') = 1 OR COALESCE(json_array_length(data, '$.sender_categories'), 0) > 0)`, fileID) > 0
}

// ruleConditions proposes conditions from the document (§14.2 steps 1–3).
func (d *Daemon) ruleConditions(dr RuleDraft, doc rules.Doc, pr *decide.Proposal) []RuleCondition {
	p := d.cfg.Policy
	var out []RuleCondition
	var foreign, own []string
	for _, i := range doc.IBANs {
		if _, mine := p.Accounts[i]; mine {
			own = append(own, i)
		} else {
			foreign = append(foreign, i)
		}
	}
	if len(foreign) == 1 {
		out = append(out, RuleCondition{Key: CondIBAN, Value: foreign[0], Used: true, leaf: rulesrepo.Leaf{Field: "ibans", Op: "contains", Value: foreign[0]}})
	}
	// The sender as it stands in the document: the label itself, or what the proposal read.
	head := foldCase.String(doc.TextHead)
	var words []string
	for id, c := range p.Categories {
		words = append(words, id, c.Label)
	}
	names := []string{extract.Normalize(dr.Issuer)}
	if pr != nil {
		names = append(names, pr.IssuerText)
	}
	for _, name := range names {
		if i := strings.Index(head, foldCase.String(name)); name != "" && i >= 0 && grounding.Issuer(doc.TextHead, name, words...) {
			shown := name
			if len(head) == len(doc.TextHead) { // folding kept the positions: show it as printed
				shown = doc.TextHead[i : i+len(foldCase.String(name))]
			}
			out = append(out, RuleCondition{Key: CondSender, Value: shown, Used: true, leaf: rulesrepo.Leaf{Field: "text_head", Op: "contains", Value: shown}})
			break
		}
	}
	cat := p.Categories[dr.Category]
	if cat.Template == "statement" && cat.SeparateBy != config.SeparateByAccount && len(own) == 1 {
		out = append(out, RuleCondition{Key: CondOwn, Value: own[0], Used: true, leaf: rulesrepo.Leaf{Field: "ibans", Op: "contains", Value: own[0]}})
	}
	for _, t := range append([]string{cat.Label}, cat.SignalTerms...) { // what tells the kinds apart
		if f := foldCase.String(t); t != "" && strings.Contains(head, f) {
			out = append(out, RuleCondition{Key: CondTerm + t, Value: t, Used: dr.Suggested, leaf: rulesrepo.Leaf{Field: "text_head", Op: "contains", Value: t}})
		}
	}
	return out
}

// extendRules reads the rules file and adds the rule. The result is parsed, so an invalid one is
// never written.
func (d *Daemon) extendRules(r rulesrepo.NewRule) (*newRules, error) {
	old, err := os.ReadFile(filepath.Join(d.cfg.Policy.Paths.RulesRepo, RulesFile))
	if err != nil {
		return nil, fmt.Errorf("pipeline: rules: %w", err)
	}
	cats := map[string]bool{}
	for id := range d.cfg.Policy.Categories {
		cats[id] = true
	}
	now, err := rules.Parse(old, cats)
	if err != nil {
		return nil, control.Errorf(control.CodeConflict, "rules.yaml is not valid at the moment; see the page Rules")
	}
	var ids []string
	for _, x := range now.File.Rules {
		ids = append(ids, x.ID)
	}
	r.ID = rulesrepo.NextID(ids)
	next := rulesrepo.Extend(old, r)
	c, err := rules.Parse(next, cats)
	if err != nil || len(c.File.Rules) != len(ids)+1 || c.File.Rules[len(ids)].ID != r.ID {
		return nil, control.Errorf(control.CodeConflict, "rules.yaml cannot be extended automatically; it has to end with the list of rules")
	}
	return &newRules{old: old, next: next, compiled: c, rule: r}, nil
}

// checkRule tries the rules with the draft on the document and on the archive (§14.3).
func (d *Daemon) checkRule(dr *RuleDraft, next *rules.Compiled, origin rules.Doc) error {
	p := d.cfg.Policy
	res := next.Evaluate(origin)
	switch {
	case res.Conflict:
		dr.Origin = "another rule with the same priority decides something else: " + strings.Join(res.Matched, ", ")
	case res.Winner == nil:
		dr.Origin = "the conditions do not apply to this document"
	case res.Winner.ID != dr.ID:
		dr.Origin = "the rule " + res.Winner.ID + " goes first; a lower number under “Order” changes that"
	default:
		w := dates.Window{Today: dates.FromTime(d.clk.Now().In(p.Location)), PastYears: p.Extraction.DateWindow.PastYears, FutureDays: p.Extraction.DateWindow.FutureDays}
		_, src, ambiguous := decide.ResolveDate(nil, dates.Generic(origin.Text, w, p.Categories[dr.Category].Template == "statement"))
		dr.DateOpen = !p.HasPayment(dr.Category) && (src == "" || ambiguous)
	}
	err := d.rows(`SELECT file_id, COALESCE(rel_path, original_name), original_name, COALESCE(category, ''), COALESCE(issuer, '') FROM files
		WHERE status = 'archived' ORDER BY COALESCE(doc_date, '') DESC, file_id`, nil, func(scan func(...any) error) error {
		var c RuleChange
		var original string
		if err := scan(&c.FileID, &c.Name, &original, &c.Category, &c.Issuer); err != nil {
			return err
		}
		text := d.cachedText(c.FileID)
		if text == "" {
			return nil
		}
		doc := rules.Doc{Text: text, TextHead: extract.TextHead(text, p.Extraction.TextHeadChars), Filename: original, IBANs: extract.IBANs(text)}
		now := next.Evaluate(doc)
		ours := now.Winner != nil && now.Winner.ID == dr.ID
		if ours {
			dr.Matches++
		}
		before := d.run.rules.Evaluate(doc)
		other := ours && c.Category != "" && (c.Category != dr.Category || foldCase.String(c.Issuer) != foldCase.String(dr.Issuer))
		if !other && !(ours && before.Winner != nil) && !(now.Conflict && !before.Conflict) {
			return nil
		}
		dr.Changed++
		if len(dr.Changes) < maxRuleChanges {
			c.Name = baseName(c.Name) + filepath.Ext(c.Name)
			dr.Changes = append(dr.Changes, c)
		}
		return nil
	})
	sort.SliceStable(dr.Changes, func(i, j int) bool { return dr.Changes[i].Category < dr.Changes[j].Category })
	return err
}

func (d *Daemon) createRule(reviewID string, in RuleInput, accept bool, actorID string) (RuleDraft, error) {
	if err := d.gateErr(); err != nil {
		return RuleDraft{}, err
	}
	in.Proposed = false
	dr, nr, err := d.draftRule(reviewID, in)
	if err != nil {
		return dr, err
	}
	switch {
	case len(dr.Errors) > 0:
		return dr, dr.Errors
	case dr.Origin != "":
		return dr, control.Errorf(control.CodeConflict, "The rule was not created: %s", dr.Origin)
	case dr.Changed > 0 && !accept:
		return dr, control.Errorf(control.CodeConflict, "Please accept the effect on archived documents first, or make the conditions stricter")
	}
	leaves := []event.Leaf{}
	for _, l := range nr.rule.All {
		v := l.Value
		if l.Field == "ibans" { // IBANs never enter the journal
			v = "•••• " + v[max(len(v)-4, 0):]
		}
		leaves = append(leaves, event.Leaf{Field: l.Field, Op: l.Op, Value: v})
	}
	draft := event.RuleDraft{Category: nr.rule.Category, Issuer: nr.rule.Issuer, Priority: nr.rule.Priority, All: leaves}
	if _, err := d.appendAs(journal.Event{Actor: journal.ActorUser, ActorID: actorID,
		Data: event.RuleProposed{ReviewID: reviewID, Draft: draft, OriginOK: true, ArchiveChanges: dr.Changed}}); err != nil {
		return dr, err
	}
	path := filepath.Join(d.cfg.Policy.Paths.RulesRepo, RulesFile)
	if err := rulesrepo.Replace(path, nr.old, nr.next); err != nil {
		d.log.Error("rule not written", "error", err.Error())
		return dr, control.Errorf(control.CodeConflict, "rules.yaml could not be written; it was changed at the same time, or TidySafe has no right to write it")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	commit, err := rulesrepo.Commit(ctx, d.cfg.Policy.Paths.Tools.Git, d.cfg.Policy.Paths.RulesRepo, RulesFile, "rule "+dr.ID+" from "+reviewID)
	d.ruleCommitted(err)
	if err := d.loadRules(); err != nil {
		return dr, err // cannot happen: the same bytes were parsed above
	}
	if _, err := d.appendAs(journal.Event{Actor: journal.ActorUser, ActorID: actorID,
		Data: event.RuleCreated{RuleID: dr.ID, Origin: reviewID, Commit: commit, RulesSHA256: d.rulesSHA256}}); err != nil {
		return dr, err
	}
	return dr, d.logConfigLoaded("rule_created")
}

// ruleCommitted raises or clears the attention item of §14.4: the rule is in force either way.
func (d *Daemon) ruleCommitted(err error) {
	kind := "rules_commit_failed"
	if err != nil {
		d.log.Error("rule not committed", "error", err.Error())
		if errors.Is(err, rulesrepo.ErrHasRemote) || errors.Is(err, rulesrepo.ErrIncludes) {
			kind = "rules_repo_has_remote"
		}
		d.setAttention(kind, true, "warning", "")
		return
	}
	for _, k := range []string{kind, "rules_repo_has_remote"} {
		if d.attentionActive(k) {
			d.setAttention(k, false, "warning", "")
		}
	}
}
