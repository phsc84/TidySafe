package pcsetup

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/pcapp"
	"github.com/phsc84/tidysafe/internal/version"
)

// The pages of an installation run (§20.3.1).

// sentence makes a finished sentence of an error text.
func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	s = strings.ToUpper(s[:1]) + s[1:]
	if !strings.ContainsAny(s[len(s)-1:], ".!?") {
		s += "."
	}
	return s
}

// unreachablePage says that the Mac does not answer; again: the user wants to try again.
func (e *Env) unreachablePage(ctx context.Context, cfg pcapp.Config, cause error) (again bool) {
	a, err := e.UI.Result(ctx, ResultPage{Kind: ResultUnchanged, Title: "The Mac is not reachable", Again: "Try again",
		Text: []string{"No connection to " + cfg.SSHAddr() + ". Is the Mac on, and are both on the same network? On the Mac, Remote Login has to be on (System Settings, General, Sharing)."}, Details: cause.Error()})
	return err == nil && a == ActionAgain
}

func (e *Env) stopPage(ctx context.Context, title, text string) error {
	e.UI.Result(ctx, ResultPage{Kind: ResultUnchanged, Title: title, Text: []string{text}})
	return errStop
}

// --- Overview ---

// planPage makes the overview from the lines of the script.
func planPage(title string, facts []Fact, plan []Event) OverviewPage {
	p := OverviewPage{Title: title, Facts: facts, Button: "Install",
		Text: "TidySafe is stopped for a few minutes meanwhile. Your documents are not changed."}
	for _, ev := range plan {
		text := ev.Fields[1]
		switch ev.Fields[0] {
		case "new":
			p.New = append(p.New, text)
		case "same":
			p.Same = append(p.Same, text)
		case "warn":
			p.Notes = append(p.Notes, text)
		case "name":
			p.Names = append(p.Names, text)
		}
	}
	if len(p.New) == 0 {
		p.Text = "Everything is set up. Installing again repairs it. TidySafe is stopped for a few minutes meanwhile. Your documents are not changed."
		p.Button = "Repair"
	}
	return p
}

// versionPage adds the versions of the Mac ("" = none) and of this app to the overview.
func (e *Env) versionPage(mac string, plan []Event) OverviewPage {
	title := "Update TidySafe on the Mac"
	cmp := version.Compare(mac, e.Version)
	switch {
	case mac == "":
		title = "Install TidySafe on the Mac"
	case cmp == version.Same:
		title = "TidySafe on the Mac is up to date"
	}
	var facts []Fact
	if mac != "" {
		onMac := e.versionText(mac)
		if !version.Parse(mac).OK && version.Parse(e.Version).OK {
			onMac = "an earlier version"
		}
		facts = append(facts, Fact{"On the Mac", onMac})
	}
	p := planPage(title, append(facts, Fact{"This app", e.versionText(e.Version)}), plan)
	if mac != "" && cmp == version.Newer {
		p.Title = "This app is older than TidySafe on the Mac"
		p.Warning = "Installing would be a step back. Better use the newer tidysafe-pc.exe."
		p.Button, p.Careful = "Install older version", true
	}
	return p
}

var modeText = map[string]string{
	"dry_run":    "TidySafe runs in dry run: it only shows what it would do. Nothing is filed.",
	"supervised": "TidySafe runs supervised: nothing is filed without your approval.",
	"live":       "TidySafe runs live: clear documents are filed without asking, the others wait for you.",
}

func (r *installRun) donePage(title string) ResultPage {
	p := ResultPage{Kind: ResultDone, Title: title, Details: r.details()}
	if t := modeText[r.mode]; t != "" {
		p.Done = append(p.Done, t)
	}
	r.warnings = slices.Compact(r.warnings)
	if n := len(r.warnings); n > 0 {
		p.Kind, p.Notes = ResultNotes, r.warnings
		p.Title = "TidySafe runs, with 1 note"
		if n > 1 {
			p.Title = "TidySafe runs, with " + strconv.Itoa(n) + " notes"
		}
	}
	return p
}

const macStatusCmd = "/usr/local/bin/tidysafe status"

// failedPage says what is known about the Mac now; it does not guess.
func (e *Env) failedPage(ctx context.Context, m Mac, r *installRun) (again bool, err error) {
	p := ResultPage{Text: []string{r.reason}, Details: r.details(), Again: "Try again", Close: r.back}
	switch {
	case r.lost:
		p.Kind, p.Title = ResultLost, "The connection to the Mac was lost"
		p.Text = []string{"It is not known whether TidySafe runs on the Mac now."}
		if r.began {
			p.Text = append(p.Text, "No document was changed. Installing again continues.")
		} else {
			p.Text = []string{"Nothing was changed on the Mac."}
		}
	case !r.began:
		p.Kind, p.Title = ResultUnchanged, "Nothing was changed"
	default:
		p.Kind, p.Title = ResultIncomplete, "The installation is not complete"
		sctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		_, serr := m.Output(sctx, macStatusCmd, nil)
		cancel()
		var ce *CommandError
		switch {
		case serr == nil:
			p.Text = append(p.Text, "TidySafe runs on the Mac.")
		case errors.As(serr, &ce):
			p.Text = append(p.Text, "TidySafe does not run on the Mac at the moment.")
		default:
			p.Text = append(p.Text, "It is not known whether TidySafe runs on the Mac now.")
		}
		p.Text = append(p.Text, "No document was changed. Installing again continues.")
	}
	a, err := e.UI.Result(ctx, p)
	return a == ActionAgain, err
}
