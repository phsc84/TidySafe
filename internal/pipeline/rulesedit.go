package pipeline

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/journal/event"
	"github.com/phsc84/tidysafe/internal/rules"
	"github.com/phsc84/tidysafe/internal/rulesrepo"
)

// Edit by the user (§14.5, C107, C132): the whole rules.yaml in the editor of the PC app, checked as a reload
// checks it, written and committed like a new rule.

// MaxRulesText is the largest rules.yaml that is saved; a request allows 512 KiB (§17.1).
const MaxRulesText = 200 << 10

// RulesProblem is one error of a rules file; Line is 0 if it is not known.
type RulesProblem struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

// RulesCheck is the result of a check: the problems, or the number of rules. NextID is the next
// free rule ID either way.
type RulesCheck struct {
	Problems []RulesProblem
	Rules    int
	NextID   string
}

// RulesSaved is the result of a save.
type RulesSaved struct {
	Problems     []RulesProblem `json:"problems"`
	Rules        int            `json:"rules"`
	Unchanged    bool           `json:"unchanged"`
	Commit       string         `json:"commit"`
	CommitFailed bool           `json:"commit_failed"`
	Added        []string       `json:"added"`
	Removed      []string       `json:"removed"`
	Changed      []string       `json:"changed"`
}

// RulesRead is the answer of rules_read.
type RulesRead struct {
	Text    string `json:"text"`
	Version string `json:"version"`
	NextID  string `json:"next_id"`
}

func (d *Daemon) rulesRead() (any, error) {
	b, version, err := ReadRules(d.cfg.Policy)
	if err != nil {
		d.log.Error("rules.yaml not readable", "error", err.Error())
		return nil, control.Errorf(control.CodeInternal, "rules.yaml cannot be read; see the log on the Mac")
	}
	return RulesRead{Text: string(b), Version: version, NextID: CheckRulesText(d.cfg.Policy, b).NextID}, nil
}

// ReadRules reads rules.yaml as it is on disk, and its version (sha256).
func ReadRules(p *config.Policy) ([]byte, string, error) {
	b, err := os.ReadFile(filepath.Join(p.Paths.RulesRepo, RulesFile))
	if err != nil {
		return nil, "", err
	}
	return b, rulesVersion(b), nil
}

func rulesVersion(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// NormalizeRulesText makes the text of an editor a file: line ends \n (Windows sends \r\n), and a
// \n at the end.
func NormalizeRulesText(text string) []byte {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return []byte(text)
}

var (
	yamlLineRE = regexp.MustCompile(`^(?:yaml: )?line (\d+): (.*)$`)
	ruleRefRE  = regexp.MustCompile(`^rules\[(\d+)\]`)
)

// CheckRulesText checks a rules file strictly, as a reload does (§7.2), and finds the line of
// each problem.
func CheckRulesText(p *config.Policy, text []byte) RulesCheck {
	var loose struct {
		Rules []struct {
			ID string `yaml:"id"`
		} `yaml:"rules"`
	}
	yaml.Unmarshal(text, &loose) // only for the next ID; errors are the check's
	var ids []string
	for _, r := range loose.Rules {
		ids = append(ids, r.ID)
	}
	c := RulesCheck{NextID: rulesrepo.NextID(ids)}
	if len(text) > MaxRulesText {
		c.Problems = []RulesProblem{{Text: "the file is larger than " + strconv.Itoa(MaxRulesText>>10) + " KiB"}}
		return c
	}
	cats := map[string]bool{}
	for id := range p.Categories {
		cats[id] = true
	}
	compiled, err := rules.Parse(text, cats)
	if err == nil {
		c.Rules = len(compiled.File.Rules)
		return c
	}
	var ve *rules.ValidationError
	if !errors.As(err, &ve) {
		c.Problems = []RulesProblem{{Text: err.Error()}}
		return c
	}
	lines := ruleLines(text)
	for _, problem := range ve.Problems {
		for _, t := range strings.Split(problem, "\n") {
			t = strings.TrimSpace(t)
			if t == "" || t == "yaml: unmarshal errors:" {
				continue
			}
			pr := RulesProblem{Text: strings.TrimPrefix(t, "yaml: ")}
			if m := yamlLineRE.FindStringSubmatch(t); m != nil {
				pr.Line, _ = strconv.Atoi(m[1])
				pr.Text = m[2]
			} else if m := ruleRefRE.FindStringSubmatch(t); m != nil {
				if i, err := strconv.Atoi(m[1]); err == nil && i < len(lines) {
					pr.Line = lines[i]
				}
			}
			c.Problems = append(c.Problems, pr)
		}
	}
	return c
}

// ruleLines are the lines where the rules of a file start.
func ruleLines(text []byte) []int {
	var doc yaml.Node
	if yaml.Unmarshal(text, &doc) != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	m := doc.Content[0].Content
	for i := 0; i+1 < len(m); i += 2 {
		if m[i].Value == "rules" && m[i+1].Kind == yaml.SequenceNode {
			var out []int
			for _, r := range m[i+1].Content {
				out = append(out, r.Line)
			}
			return out
		}
	}
	return nil
}

// ruleDiff names the rules a change added, removed or changed, by ID.
func ruleDiff(old, next []byte) (added, removed, changed []string) {
	byID := func(b []byte) map[string]any {
		var f struct {
			Rules []map[string]any `yaml:"rules"`
		}
		yaml.Unmarshal(b, &f) // an old file may be faulty; its rules count as far as they parse
		out := map[string]any{}
		for _, r := range f.Rules {
			if id, ok := r["id"].(string); ok {
				out[id] = r
			}
		}
		return out
	}
	a, b := byID(old), byID(next)
	added, removed, changed = []string{}, []string{}, []string{}
	for id, r := range b {
		switch o, ok := a[id]; {
		case !ok:
			added = append(added, id)
		case !reflect.DeepEqual(o, r):
			changed = append(changed, id)
		}
	}
	for id := range a {
		if _, ok := b[id]; !ok {
			removed = append(removed, id)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	sort.Strings(changed)
	return added, removed, changed
}

// ErrRulesInvalid says that the edited text did not pass the check; RulesSaved has the problems.
var ErrRulesInvalid = errors.New("pipeline: the rules do not pass the check")

// saveRules checks the text the user edited and puts it in force (§14.5). version is the sha256 of
// the file the edit started from.
func (d *Daemon) saveRules(text []byte, version, actorID string) (RulesSaved, error) {
	if err := d.gateErr(); err != nil {
		return RulesSaved{}, err
	}
	text = NormalizeRulesText(string(text))
	path := filepath.Join(d.cfg.Policy.Paths.RulesRepo, RulesFile)
	old, err := os.ReadFile(path)
	if err != nil {
		return RulesSaved{}, err
	}
	changedMeanwhile := control.Errorf(control.CodeConflict, "rules.yaml changed meanwhile, e.g. by a new rule made in the window; start again with the rules now in force")
	if rulesVersion(old) != version {
		return RulesSaved{}, changedMeanwhile
	}
	check := CheckRulesText(d.cfg.Policy, text)
	s := RulesSaved{Problems: check.Problems, Rules: check.Rules}
	if len(s.Problems) > 0 {
		return s, ErrRulesInvalid
	}
	if bytes.Equal(old, text) {
		s.Unchanged = true
		return s, nil
	}
	s.Added, s.Removed, s.Changed = ruleDiff(old, text)
	if err := rulesrepo.Overwrite(path, old, text); err != nil {
		if errors.Is(err, rulesrepo.ErrChanged) {
			return RulesSaved{}, changedMeanwhile
		}
		d.log.Error("rules not written", "error", err.Error())
		return RulesSaved{}, control.Errorf(control.CodeConflict, "rules.yaml could not be written; TidySafe may have no right to write it")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	s.Commit, err = rulesrepo.Commit(ctx, d.cfg.Policy.Paths.Tools.Git, d.cfg.Policy.Paths.RulesRepo, RulesFile, "rules edited by the user")
	s.CommitFailed = err != nil
	d.ruleCommitted(err)
	if err := d.loadRules(); err != nil {
		return s, err // cannot happen: the same bytes were checked above
	}
	if _, err := d.appendAs(journal.Event{Actor: journal.ActorUser, ActorID: actorID,
		Data: event.RulesEdited{Before: rulesVersion(old), RulesSHA256: d.rulesSHA256, Commit: s.Commit, Added: s.Added, Removed: s.Removed, Changed: s.Changed}}); err != nil {
		return s, err
	}
	return s, d.logConfigLoaded("rules_edited")
}
