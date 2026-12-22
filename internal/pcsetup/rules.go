package pcsetup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// Edit rules… (§20.3.1, C132): the rules in force in Notepad; the daemon checks, saves and records
// them (§14.5). Unlike the settings they need no installer and no sudo: the admin login may use the
// daemon's control socket.

const (
	macRulesGetCmd = "/usr/local/bin/tidysafe rules get"
	macRulesPutCmd = "/usr/local/bin/tidysafe rules put"
)

// rulesFile and rulesSaved are the JSON of `tidysafe rules get` and `rules put` (§17.2).
type rulesFile struct {
	Text    string `json:"text"`
	Version string `json:"version"`
	NextID  string `json:"next_id,omitempty"`
}

type rulesSaved struct {
	Problems []struct {
		Line int    `json:"line"`
		Text string `json:"text"`
	} `json:"problems"`
	Rules        int    `json:"rules"`
	Unchanged    bool   `json:"unchanged"`
	Commit       string `json:"commit"`
	CommitFailed bool   `json:"commit_failed"`
}

// EditRules is the maintenance run Edit rules… (§20.3.1).
func EditRules(ctx context.Context, e *Env) error {
	cfg, err := pcapp.LoadConfig(e.Files.Config())
	if err != nil {
		return fmt.Errorf("%w; run setup", err)
	}
	e.step("edit the rules (admin login " + cfg.AdminUser + "@" + cfg.Host + ")")
	m, pw, err := e.login(ctx, cfg)
	if err != nil {
		return err
	}
	defer m.Close()
	clear(pw) // only the login needs it
	out, err := m.Output(ctx, macRulesGetCmd, nil)
	if err != nil {
		if strings.Contains(err.Error(), "usage:") {
			return errors.New("TidySafe on the Mac is too old for this: Update the Mac… in the tray first")
		}
		return fmt.Errorf("the rules could not be read: %w", err)
	}
	var cur rulesFile
	if err := json.Unmarshal(out, &cur); err != nil {
		return fmt.Errorf("the answer of the Mac: %w", err)
	}
	if cur.NextID != "" {
		e.done("The next free rule ID is " + cur.NextID + ".")
	}
	text := []byte(cur.Text)
	for {
		edited, err := e.editCopy("rules.yaml", "the rules", text)
		if err != nil {
			return err
		}
		if bytes.Equal(edited, []byte(cur.Text)) {
			e.done("Nothing changed.")
			return nil
		}
		in, err := json.Marshal(rulesFile{Text: string(edited), Version: cur.Version})
		if err != nil {
			return err
		}
		var s rulesSaved
		out, err := m.Output(ctx, macRulesPutCmd, in)
		if err == nil {
			err = json.Unmarshal(out, &s)
		}
		if err != nil { // changed meanwhile, stopped, not reachable: the user's work is kept
			return e.keepRules(edited, err)
		}
		if len(s.Problems) == 0 {
			switch {
			case s.Unchanged:
				e.done("Nothing changed.")
			case s.CommitFailed:
				e.done("Saved; the rules are in force. git did not record the change; see the log on the Mac.")
			default:
				e.done(fmt.Sprintf("Saved: %d rules are in force, commit %.7s. Waiting documents are checked again within a minute.", s.Rules, s.Commit))
			}
			return nil
		}
		e.printf("\n   Nothing was saved. rules.yaml has %d problem(s):\n", len(s.Problems))
		for _, p := range s.Problems {
			if p.Line > 0 {
				e.printf("   - line %d: %s\n", p.Line, p.Text)
			} else {
				e.printf("   - %s\n", p.Text)
			}
		}
		if !e.ask("Edit again?") {
			return ErrStopped
		}
		text = edited
	}
}

// keepRules leaves the edited text on the PC when the Mac could not take it.
func (e *Env) keepRules(text []byte, cause error) error {
	path := filepath.Join(e.Files.Dir, "rules-not-saved.yaml")
	if err := pcapp.WriteFileAtomic(path, text); err != nil {
		return fmt.Errorf("nothing was saved: %w (your text could not be kept either: %v)", cause, err)
	}
	return fmt.Errorf("nothing was saved: %w\n   Your text is in %s", cause, path)
}
