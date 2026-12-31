package pcsetup

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// Edit Mac settings… and Edit rules… with a scripted editor and a fake Mac (§20.3.1, C136).

const liveSettings = "version: 3\nruntime:\n  mode: supervised\n  scan_interval: 60s\n"

// editing runs f as the user in the editor; f returns the last answer.
func (p *pc) editing(u scriptUI, run func(context.Context, *Env) error, f func(ctx context.Context, e EditPage) EditAnswer) EditAnswer {
	p.t.Helper()
	var last EditAnswer
	u.edits = []func(EditPage) error{func(e EditPage) error {
		last = f(context.Background(), e)
		if !last.Done && !last.Saved {
			return ErrCancelled
		}
		return nil
	}}
	if len(u.passwords) == 0 {
		u.passwords = []string{"pw"}
	}
	p.script(u)
	if err := run(context.Background(), p.env); err != nil {
		p.t.Fatal(err)
	}
	p.ui.cleared()
	return last
}

func TestEditSettings(t *testing.T) {
	p := ready(t)
	change := func(from, to string) func(context.Context, EditPage) EditAnswer {
		return func(ctx context.Context, e EditPage) EditAnswer {
			return e.Save(ctx, strings.Replace(e.Content, from, to, 1))
		}
	}
	reset := func() { p.mac.inForce, p.mac.putErr, p.mac.stopped = liveSettings, nil, false }

	reset()
	if a := p.editing(scriptUI{}, EditSettings, change("x", "y")); !a.Good || !slices.Equal(p.mac.log(), []string{"policy get"}) {
		t.Errorf("unchanged: %+v %v", a, p.mac.log())
	}
	a := p.editing(scriptUI{}, EditSettings, func(ctx context.Context, e EditPage) EditAnswer {
		if e.Content != liveSettings {
			t.Errorf("content %q", e.Content)
		}
		if a := e.Check(ctx, strings.Replace(e.Content, "supervised", "live", 1)); !a.Good {
			t.Errorf("check: %+v", a)
		}
		if a := e.Check(ctx, strings.Replace(e.Content, "supervised", "dry_run", 1)); !strings.Contains(a.Text, "installs TidySafe") {
			t.Errorf("check: %+v", a)
		}
		return e.Save(ctx, strings.Replace(e.Content, "supervised", "supervized", 1))
	})
	if len(a.Problems) != 1 || a.Problems[0].Line != 3 || p.mac.inForce != liveSettings || slices.Contains(p.mac.log(), "policy put") {
		t.Errorf("typing error: %+v %v", a, p.mac.log())
	}

	// Without the installer: one password, in force at once.
	if a := p.editing(scriptUI{}, EditSettings, change("60s", "90s")); !a.Saved || a.Done || !strings.Contains(p.mac.inForce, "90s") || a.Text != "Saved. The new settings are in force." || len(p.ui.results)+len(p.ui.choice) != 0 || p.mac.logins != 1 {
		t.Errorf("plain change: %+v %+v", a, p.ui.results)
	}
	reset()
	p.mac.stopped = true
	if a := p.editing(scriptUI{}, EditSettings, change("60s", "90s")); !a.Saved || !strings.Contains(a.Text, "from its next start") {
		t.Errorf("daemon stopped: %+v %+v", a, p.ui.results)
	}

	// supervised → live only after a question that says what it does.
	for _, answer := range []int{0, -1, 1} {
		reset()
		a := p.editing(scriptUI{choices: []int{answer}}, EditSettings, change("supervised", "live"))
		if a.Saved != (answer == 1) || strings.Contains(p.mac.inForce, "live") != (answer == 1) || !strings.Contains(p.ui.choice[0].Blocks[0].Text, "filed without asking") || p.ui.choice[0].Primary != -1 {
			t.Errorf("live, answer %d: %+v %q", answer, a, p.mac.inForce)
		}
	}

	// Changed on the Mac meanwhile: the text stays, Load again shows the other one.
	reset()
	a = p.editing(scriptUI{}, EditSettings, func(ctx context.Context, e EditPage) EditAnswer {
		p.mac.inForce = strings.Replace(liveSettings, "60s", "120s", 1)
		if a := e.Save(ctx, strings.Replace(e.Content, "60s", "90s", 1)); !a.Conflict || a.Done {
			t.Errorf("conflict: %+v", a)
		}
		text, a := e.Load(ctx)
		if !a.Loaded || !strings.Contains(text, "120s") {
			t.Errorf("load again: %q %+v", text, a)
		}
		return e.Save(ctx, strings.Replace(text, "120s", "90s", 1))
	})
	if !a.Saved || !strings.Contains(p.mac.inForce, "90s") {
		t.Errorf("after the conflict: %+v", a)
	}

	// The connection is lost: the password again, also when the Mac had saved already.
	for n := 1; n <= 3; n++ {
		reset()
		a := p.editing(scriptUI{passwords: []string{"pw", "pw"}}, EditSettings, func(ctx context.Context, e EditPage) EditAnswer {
			text := strings.Replace(e.Content, "60s", "90s", 1)
			if n == 3 {
				p.mac.inForce = text
			} else {
				p.mac.drop = n
			}
			return e.Save(ctx, text)
		})
		if !a.Saved || !strings.Contains(p.mac.inForce, "90s") || p.mac.logins != []int{2, 2, 1}[n-1] {
			t.Errorf("lost at command %d: %+v, %d logins", n, a, p.mac.logins)
		}
	}
	reset()
	if a := p.editing(scriptUI{}, EditSettings, func(ctx context.Context, e EditPage) EditAnswer {
		p.mac.drop = 1
		return e.Save(ctx, e.Content+"# x\n")
	}); a.Done || a.Saved || !strings.Contains(a.Text, "not signed in") {
		t.Errorf("not signed in again: %+v", a)
	}

	p.mac.inForce = ""
	if p.editing(scriptUI{}, EditSettings, nil); p.ui.result(0).Title != "TidySafe cannot show the settings" || !strings.Contains(p.ui.result(0).all(), "Run setup") {
		t.Errorf("not installed: %+v", p.ui.results)
	}
}

// Save keeps the editor open: the text can be changed and saved again and again (C189).
func TestEditSavesAgain(t *testing.T) {
	p := ready(t)
	next := func(n string) string { return strings.Replace(liveSettings, "60s", n+"s", 1) }
	p.mac.inForce = liveSettings
	p.editing(scriptUI{}, EditSettings, func(ctx context.Context, e EditPage) EditAnswer {
		if !e.Stay {
			t.Error("Save closes the editor")
		}
		for _, n := range []string{"70", "80", "60"} { // the last one is the text that was opened
			if a := e.Save(ctx, next(n)); !a.Saved || p.mac.inForce != next(n) {
				t.Errorf("%s: %+v, in force %q", n, a, p.mac.inForce)
			}
		}
		if a := e.Save(ctx, next("60")); a.Saved || !a.Good || !strings.Contains(a.Text, "nothing to save") {
			t.Errorf("without a change: %+v", a)
		}
		// Somebody else changes the settings after a save.
		p.mac.inForce = next("99")
		if a := e.Save(ctx, next("70")); !a.Conflict || p.mac.inForce != next("99") {
			t.Errorf("conflict: %+v, in force %q", a, p.mac.inForce)
		}
		return EditAnswer{}
	})

	// The Mac does not answer after a save: the next one asks for the version first.
	ed := &editor{s: &macSession{}, what: "the settings", get: macPolicyGetCmd}
	p.mac.inForce = next("70")
	p.editing(scriptUI{}, func(ctx context.Context, e *Env) error {
		cfg, err := pcapp.LoadConfig(e.Files.Config())
		if err != nil {
			t.Fatal(err)
		}
		ed.s = &macSession{e: e, cfg: cfg, why: "x"}
		defer ed.s.close()
		for _, c := range []struct {
			cur  string
			want bool
		}{{next("70"), true}, {next("80"), false}} {
			ed.cur = macText{Text: c.cur}
			var a macAnswer
			if saved, ans := ed.put(ctx, macPolicyPutCmd, next("75"), &a); saved != c.want || ans.Conflict == c.want {
				t.Errorf("without a version, saved last %q: %t %+v", c.cur, saved, ans)
			}
		}
		return nil
	}, nil)
}

func TestFileText(t *testing.T) {
	for _, c := range [][2]string{{"a\r\nb\r\n", "a\nb\n"}, {"a", "a\n"}, {"", "\n"}} {
		if fileText(c[0]) != fileText(c[1]) {
			t.Errorf("%q is not %q", c[0], c[1])
		}
	}
	if fileText("a\n\n") == fileText("a\n") {
		t.Error("an empty line more is no change")
	}
}

// Settings that need the installer: a list, the password again, overview, progress (C136 §3).
func TestEditSettingsWithInstaller(t *testing.T) {
	p := ready(t)
	toDry := func(ctx context.Context, e EditPage) EditAnswer {
		return e.Save(ctx, strings.Replace(e.Content, "supervised", "dry_run", 1))
	}
	reset := func() { p.mac.inForce, p.mac.script = liveSettings, play(whole...) }

	reset()
	a := p.editing(scriptUI{passwords: []string{"pw", "pw"}, choices: []int{1}, overviews: []error{nil}}, EditSettings, toDry)
	if !a.Done || !strings.Contains(p.mac.inForce, "dry_run") || p.ui.result(0).Title != "The new settings are in force" || p.mac.logins != 2 {
		t.Errorf("%+v %+v", a, p.ui.results)
	}
	if !slices.Contains(p.mac.log(), "[app] "+installerCmd("new", "")+" --app") || !slices.Contains(p.mac.log(), "write install.sh") {
		t.Errorf("commands %v", p.mac.log())
	}
	if o := p.ui.overview[0]; o.Title != "Install the new settings" {
		t.Errorf("overview %+v", o)
	}
	if b := p.ui.choice[0].Blocks[1]; b.Kind != BlockBullet || b.Text != "runtime.mode" {
		t.Errorf("list %+v", p.ui.choice[0])
	}

	// Back at the list, at the password and in the overview: the editor is still open.
	for _, u := range []scriptUI{{choices: []int{0}}, {choices: []int{1}}, {choices: []int{1}, passwords: []string{"pw", "pw"}}} {
		reset()
		if a := p.editing(u, EditSettings, toDry); a.Done || a.Text != "Nothing was saved." || p.mac.inForce != liveSettings || len(p.ui.results) != 0 {
			t.Errorf("%+v %+v", a, p.ui.results)
		}
	}
	// Refused before anything changed, and stopped on the way.
	for _, c := range []struct {
		script []string
		want   string
	}{
		{[]string{"hello\t1", "stop\tno\tThe rules are not valid."}, "Nothing was saved. The rules are not valid."},
		{append(append([]string{}, start...), "stop\tyes\tThe disk is full."), "not complete"},
	} {
		reset()
		p.mac.script = play(c.script...)
		a := p.editing(scriptUI{passwords: []string{"pw", "pw"}, choices: []int{1}, overviews: []error{nil}}, EditSettings, toDry)
		if a.Done || !strings.Contains(a.Text, c.want) || p.ui.result(0).Close != "Back to the editor" || p.ui.result(0).Again == "" {
			t.Errorf("%+v %+v", a, p.ui.results)
		}
	}
}

// Edit rules… (§20.3.1, C132): the daemon checks and saves; no installer, no sudo.
func TestEditRules(t *testing.T) {
	p := ready(t)
	const old = "version: 1\nrules: []\n"
	p.mac.rules = old
	a := p.editing(scriptUI{}, EditRules, func(ctx context.Context, e EditPage) EditAnswer {
		if e.Above != "The next free rule ID is r-0008." || e.Content != old {
			t.Errorf("page %+v", e)
		}
		bad := strings.Replace(old, "rules", "ruls", 1)
		for _, a := range []EditAnswer{e.Check(ctx, bad), e.Save(ctx, bad)} {
			if len(a.Problems) != 2 || a.Problems[0].Line != 2 || a.Done {
				t.Errorf("problems: %+v", a)
			}
		}
		if a := e.Check(ctx, old+"# x\n"); !a.Good || p.mac.rules != old {
			t.Errorf("check: %+v", a)
		}
		return e.Save(ctx, old+"# x\n")
	})
	if !a.Saved || !a.Good || p.mac.rules != old+"# x\n" || !strings.Contains(a.Text, "1 rule is in force") || a.Above != "The next free rule ID is r-0008." {
		t.Errorf("%+v %+v", a, p.ui.results)
	}
	if !slices.Equal(p.mac.log(), []string{"rules get", "rules problem", "rules problem", "rules check", "rules put", "rules get"}) || p.mac.logins != 1 {
		t.Errorf("calls %v", p.mac.log())
	}
	// Refused by the daemon for another reason, or not running: the text stays and the reason is shown.
	for _, c := range []struct {
		err  error
		want string
	}{
		{&CommandError{3, "tidysafe rules_save: the daemon is not reachable on /x"}, "does not run on the Mac"},
		{&CommandError{6, "tidysafe rules_save: halted: the journal cannot be written"}, "Nothing was saved. The journal cannot be written."},
		{&CommandError{1, ""}, "did not say why"},
	} {
		p.mac.putErr = c.err
		if a := p.editing(scriptUI{}, EditRules, func(ctx context.Context, e EditPage) EditAnswer { return e.Save(ctx, old) }); a.Done || !strings.Contains(a.Text, c.want) {
			t.Errorf("%v: %+v", c.err, a)
		}
	}
	p.mac.rules = "" // an older TidySafe on the Mac
	if p.editing(scriptUI{}, EditRules, nil); !strings.Contains(p.ui.result(0).all(), "too old") {
		t.Errorf("old version: %+v", p.ui.results)
	}
}
