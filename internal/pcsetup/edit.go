package pcsetup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// Edit Mac settings… and Edit rules… (§20.3.1, C136): the text in force in the editor of the maintenance
// window; TidySafe on the Mac checks and saves it. Nothing is written to the PC's disk.

const (
	macTidySafe      = "/usr/local/bin/tidysafe"
	macRulesGetCmd   = macTidySafe + " rules get"
	macRulesCheckCmd = macTidySafe + " rules check --json"
	macRulesPutCmd   = macTidySafe + " rules put"

	macPolicyGetCmd   = macTidySafe + " policy get"
	macPolicyCheckCmd = macTidySafe + " policy check"
	macPolicyPutCmd   = macTidySafe + " policy put"
	// Before the first installation: the settings and the program in ~/tidysafe-install.
	kitPolicyCheckCmd = kit + "/bin/tidysafe policy check"
	macPolicyHereCmd  = "/bin/cat " + kit + "/policy.yaml"

	exitRefused     = 6 // of tidysafe (§17.2)
	exitUnreachable = 3
)

// macText is a file with its version, as `rules get` and `policy get` print it and the other commands
// read it (§17.2).
type macText struct {
	Text    string `json:"text"`
	Version string `json:"version,omitempty"`
	NextID  string `json:"next_id,omitempty"`
}

// macAnswer is what the check and put commands print; each uses a part of it.
type macAnswer struct {
	Problems []Problem `json:"problems"`

	Mode           string   `json:"mode"`
	Changed        []string `json:"changed"`
	NeedsInstaller []string `json:"needs_installer"`
	Applied        bool     `json:"applied"`

	Rules        int    `json:"rules"`
	Unchanged    bool   `json:"unchanged"`
	CommitFailed bool   `json:"commit_failed"`
	NextID       string `json:"next_id"`
}

// macSession is the admin login of an editor. It may stay open for hours, so a lost connection asks
// for the password again.
type macSession struct {
	e   *Env
	cfg pcapp.Config
	why string
	m   Mac
}

func (s *macSession) close() {
	if s.m != nil {
		s.m.Close()
		s.m = nil
	}
}

// call runs a command with in as JSON on its stdin and reads its answer into out.
func (s *macSession) call(ctx context.Context, cmd string, in, out any) error {
	var stdin []byte
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		stdin = b
	}
	var b []byte
	if err := s.do(ctx, func(m Mac) (err error) { b, err = m.Output(ctx, cmd, stdin); return err }); err != nil {
		return err
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("the answer of the Mac: %w", err)
	}
	return nil
}

// do runs f with the login; if the connection is lost, once more with a new one.
func (s *macSession) do(ctx context.Context, f func(m Mac) error) error {
	for try := 1; ; try++ {
		if s.m == nil {
			m, pw, err := s.e.signIn(ctx, s.cfg, s.why)
			if err != nil {
				return err
			}
			clear(pw) // only the login needs it
			s.m = m
		}
		err := f(s.m)
		var ce *CommandError
		if err == nil || errors.As(err, &ce) || ctx.Err() != nil || try == 2 {
			return err
		}
		s.close()
		s.why = "The connection to the Mac was lost. Your text is still here. Sign in again to go on."
	}
}

// editor is one open file: the rules or the settings.
type editor struct {
	s           *macSession
	what        string // the rules, the settings
	get         string
	cur         macText // on the Mac
	check       string
	saveText    func(ctx context.Context, ed *editor, text string) EditAnswer
	title, text string
}

// above is the text directly above the rules.
func (ed *editor) above() string {
	if ed.cur.NextID == "" {
		return ""
	}
	return "The next free rule ID is " + ed.cur.NextID + "."
}

// follow asks for the version of the text that was just saved, so that it can be changed and saved again. same is
// false if the Mac has another text by now.
func (ed *editor) follow(ctx context.Context, text string) (same bool, err error) {
	ed.cur = macText{Text: text, NextID: ed.cur.NextID} // without a version until it is known
	var now macText
	if err := ed.s.call(ctx, ed.get, nil, &now); err != nil {
		return false, err
	}
	if fileText(now.Text) != fileText(text) {
		return false, nil
	}
	ed.cur.Version, ed.cur.NextID = now.Version, now.NextID
	return true, nil
}

// fileText is a text as the Mac writes it: it takes the line ends of Windows out of the rules and ends the last line.
func fileText(text string) string {
	return strings.TrimSuffix(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
}

// EditSettings is the maintenance run Edit Mac settings… (§20.3.1).
func EditSettings(ctx context.Context, e *Env) error {
	return e.edit(ctx, &editor{what: "the settings", get: macPolicyGetCmd, check: macPolicyCheckCmd, title: "Settings", saveText: saveSettings,
		text: "These are the settings in force. TidySafe checks them before it saves them; most of them count at once."})
}

// EditRules is the maintenance run Edit rules… (§20.3.1, C132).
func EditRules(ctx context.Context, e *Env) error {
	return e.edit(ctx, &editor{what: "the rules", get: macRulesGetCmd, check: macRulesCheckCmd, title: "Rules", saveText: saveRules,
		text: "These are the rules in force. TidySafe checks them before it saves them, and records every change."})
}

func (e *Env) edit(ctx context.Context, ed *editor) error {
	cfg, err := pcapp.LoadConfig(e.Files.Config())
	if err != nil {
		return ended(e.stopPage(ctx, "Setup is not finished", "This PC is not connected to a Mac yet. Run setup first."))
	}
	ed.s = &macSession{e: e, cfg: cfg, why: "To change " + ed.what + ", TidySafe needs your Mac password."}
	defer ed.s.close()
	if err := ed.s.call(ctx, ed.get, nil, &ed.cur); err != nil {
		var ce *CommandError
		if !errors.As(err, &ce) {
			return ended(err)
		}
		return ended(e.stopPage(ctx, "TidySafe cannot show "+ed.what, commandReason(ce)))
	}
	return ended(e.UI.Edit(ctx, EditPage{Title: ed.title, Text: ed.text, Above: ed.above(), Content: ed.cur.Text, Button: "Save", Stay: true,
		Check: ed.checkText, Load: ed.load,
		Save: func(ctx context.Context, text string) EditAnswer {
			if text == ed.cur.Text {
				return EditAnswer{Good: true, Text: "Nothing changed, so there is nothing to save."}
			}
			return ed.saveText(ctx, ed, text)
		}}))
}

// commandReason says in words why a command on the Mac refused.
func commandReason(ce *CommandError) string {
	switch {
	case ce.Status == 127, ce.Status == 126:
		return "TidySafe is not installed on the Mac yet. Run setup first."
	case ce.Status == 2 && strings.Contains(ce.Message, "usage:"):
		return "TidySafe on the Mac is too old for this. Choose Update the Mac… in the TidySafe menu of the tray first."
	case ce.Status == exitUnreachable:
		return "TidySafe does not run on the Mac at the moment. It checks and saves the rules, so it has to run. Update the Mac… in the TidySafe menu of the tray starts it again."
	}
	msg := ce.Message
	// "tidysafe rules_save: conflict: text" → "text"
	for range 2 {
		if a, b, ok := strings.Cut(msg, ": "); ok && (strings.HasPrefix(a, "tidysafe ") || !strings.Contains(a, " ")) {
			msg = b
		}
	}
	if msg == "" {
		return "The Mac did not say why."
	}
	return sentence(msg)
}

// failed is the answer when a command did not get through; the text stays in the window.
func (ed *editor) failed(err error) EditAnswer {
	var ce *CommandError
	switch {
	case errors.Is(err, errStop), errors.Is(err, ErrCancelled):
		return EditAnswer{Text: "Nothing was saved, because TidySafe is not signed in to the Mac."}
	case errors.As(err, &ce):
		return EditAnswer{Text: "Nothing was saved. " + commandReason(ce)}
	}
	return EditAnswer{Text: "Nothing was saved. The Mac did not answer: " + sentence(err.Error())}
}

func problems(ps []Problem) EditAnswer { return EditAnswer{Problems: ps} }

func (ed *editor) checkText(ctx context.Context, text string) EditAnswer {
	var a macAnswer
	if err := ed.s.call(ctx, ed.check, macText{Text: text}, &a); err != nil {
		return ed.failed(err)
	}
	if len(a.Problems) > 0 {
		return problems(a.Problems)
	}
	t := "No problems found. Nothing is saved yet."
	if len(a.NeedsInstaller) > 0 {
		t += " Saving these changes installs TidySafe on the Mac again."
	}
	return EditAnswer{Good: true, Text: t}
}

// load reads the text on the Mac again.
func (ed *editor) load(ctx context.Context) (string, EditAnswer) {
	var t macText
	if err := ed.s.call(ctx, ed.get, nil, &t); err != nil {
		return "", ed.failed(err)
	}
	ed.cur = t
	return t.Text, EditAnswer{Good: true, Loaded: true, Above: ed.above(), Text: "This is the text on the Mac now."}
}

// put saves text. saved is false if ans says why not.
func (ed *editor) put(ctx context.Context, cmd, text string, a *macAnswer) (saved bool, ans EditAnswer) {
	conflict := EditAnswer{Conflict: true, Text: strings.ToUpper(ed.what[:1]) + ed.what[1:] + " were changed on the Mac while you were editing. Nothing was saved."}
	if ed.cur.Version == "" { // the Mac did not answer after the last save
		if same, err := ed.follow(ctx, ed.cur.Text); err != nil {
			return false, ed.failed(err)
		} else if !same {
			return false, conflict
		}
	}
	err := ed.s.call(ctx, cmd, macText{Text: text, Version: ed.cur.Version}, a)
	var ce *CommandError
	if errors.As(err, &ce) && ce.Status == exitRefused && strings.Contains(ce.Message, "conflict") {
		var now macText
		if err := ed.s.call(ctx, ed.get, nil, &now); err == nil && now.Text == text {
			// The Mac had saved it before the connection was lost.
			ed.cur, a.Applied = now, true
			return true, EditAnswer{}
		}
		return false, conflict
	}
	if err != nil {
		return false, ed.failed(err)
	}
	if len(a.Problems) > 0 {
		return false, problems(a.Problems)
	}
	return true, EditAnswer{}
}

// saved is the answer when text is on the Mac; warning is what went wrong nevertheless.
func (ed *editor) saved(ctx context.Context, text, message, warning string) EditAnswer {
	ed.follow(ctx, text) //nolint:errcheck // asked again before the next save
	a := EditAnswer{Saved: true, Good: warning == "", Warn: warning != "", Text: message, Above: ed.above()}
	if warning != "" {
		a.Text += " " + warning
	}
	return a
}

func saveRules(ctx context.Context, ed *editor, text string) EditAnswer {
	var a macAnswer
	if ok, ans := ed.put(ctx, macRulesPutCmd, text, &a); !ok {
		return ans
	}
	warning := ""
	if a.CommitFailed {
		warning = "The history of the rules (git) did not record this change. The log on the Mac says why."
	}
	n := "The rules are"
	if a.Rules == 1 {
		n = "1 rule is"
	} else if a.Rules > 1 {
		n = strconv.Itoa(a.Rules) + " rules are"
	}
	return ed.saved(ctx, text, "Saved. "+n+" in force. Waiting documents are checked again within a minute.", warning)
}

func saveSettings(ctx context.Context, ed *editor, text string) EditAnswer {
	var a macAnswer
	if err := ed.s.call(ctx, ed.check, macText{Text: text}, &a); err != nil {
		return ed.failed(err)
	}
	if len(a.Problems) > 0 {
		return problems(a.Problems)
	}
	const mode = "runtime.mode"
	if slices.Contains(a.Changed, mode) && !slices.Contains(a.NeedsInstaller, mode) && !ed.s.e.askMode(ctx, a.Mode) {
		return EditAnswer{Text: "Nothing was saved."}
	}
	a = macAnswer{}
	if ok, ans := ed.put(ctx, macPolicyPutCmd, text, &a); !ok {
		return ans
	}
	if len(a.NeedsInstaller) > 0 {
		return ed.install(ctx, text, a.NeedsInstaller)
	}
	if !a.Applied {
		return ed.saved(ctx, text, "Saved. TidySafe does not run on the Mac at the moment, or it is busy. The new settings count from its next start or its next look at the inbox.", "")
	}
	return ed.saved(ctx, text, "Saved. The new settings are in force.", "")
}

// askMode asks before supervised becomes live or the other way round (C136).
func (e *Env) askMode(ctx context.Context, mode string) bool {
	title := "Change the mode to " + mode + "?"
	i, err := e.UI.Choose(ctx, ChoicePage{Title: title, Primary: -1, Cancel: 0, Buttons: []string{"Back to the editor", "Change the mode"},
		Blocks: []Block{{Text: modeText[mode]}, {Text: "Documents that are filed already stay where they are. You can change the mode back at any time."}}})
	return err == nil && i == 1
}

// install puts settings in force that only the installer can change.
func (ed *editor) install(ctx context.Context, text string, keys []string) EditAnswer {
	const back = "Back to the editor"
	e, nothing := ed.s.e, EditAnswer{Text: "Nothing was saved."}
	blocks := []Block{{Text: "TidySafe has to be installed on the Mac again, because these settings change what it may do there or are read only at its start:"}}
	for _, k := range keys {
		blocks = append(blocks, Block{Kind: BlockBullet, Text: k})
	}
	blocks = append(blocks, Block{Text: "TidySafe needs your Mac password once more. Before anything changes, you see what the installer will do."})
	if i, err := e.UI.Choose(ctx, ChoicePage{Title: "These changes need the installer", Primary: 1, Cancel: 0, Buttons: []string{back, "Go on"}, Blocks: blocks}); err != nil || i != 1 {
		return nothing
	}
	for {
		e := e.tracked("Installing the new settings", macSteps())
		m, pw, err := e.signIn(ctx, ed.s.cfg, "To install the new settings, TidySafe needs your Mac password.")
		if err != nil {
			return nothing
		}
		e.track.Begin(stepCopy)
		if err := macWrite(ctx, m, "policy.yaml", []byte(text)); err != nil {
			clear(pw)
			m.Close()
			return EditAnswer{Text: "Nothing was saved. " + sentence(err.Error())}
		}
		mac := macVersion(ctx, m)
		r := &installRun{e: e, settings: "new", back: back, overview: func(plan []Event) OverviewPage {
			p := e.versionPage(mac, plan)
			if mac == e.Version {
				p.Title, p.Facts = "Install the new settings", nil
			}
			return p
		}}
		if err := r.askAccess(ctx, m, ed.s.cfg); err != nil {
			clear(pw)
			m.Close()
			return EditAnswer{Text: "Nothing was saved. " + sentence(err.Error())}
		}
		err = r.run(ctx, m, pw)
		if err == nil {
			r.noteConnection(ctx, m, ed.s.cfg)
			e.track.Done()
			e.UI.Result(ctx, r.donePage("The new settings are in force"))
			m.Close()
			return EditAnswer{Done: true}
		}
		if errors.Is(err, ErrCancelled) {
			m.Close()
			return nothing
		}
		again, err := e.failedPage(ctx, m, r)
		m.Close()
		if again && err == nil {
			continue
		}
		if !r.began && !r.lost {
			return EditAnswer{Text: "Nothing was saved. " + r.reason}
		}
		// The installer may have put the text in force before it stopped.
		if _, ans := ed.load(ctx); !ans.Loaded {
			return EditAnswer{Text: "The installation is not complete. " + r.reason}
		}
		if ed.cur.Text == text {
			return EditAnswer{Saved: true, Warn: true, Text: "The settings are on the Mac, but the installation is not complete. Choose Update the Mac… in the TidySafe menu of the tray to complete it."}
		}
		return EditAnswer{Text: "The installation is not complete, and the new settings are not in force. Save again to go on."}
	}
}
