package pcsetup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/pcapp"
	"github.com/phsc84/tidysafe/internal/wire"
)

// Removing TidySafe (§20.3.3, C146).

var removeAll = []string{"hello\t1", "plan\tnew\tTidySafe stops", "plan\twarn\tThese PCs too: PC2", "?confirm", "step\tstop", "step\tdocuments", "kept\tDocuments: /Volumes/x",
	"step\tarchive", "step\tllm", "step\tsystem", "step\tfiles", "step\tcheck", "todo\tFull Disk Access", "done\tall\tyes"}

var revoke = []string{"hello\t1", "step\trevoke", "ok\tgone", "done\tpc\tyes"}

// used is a PC in use, with everything the app ever writes.
func used(t *testing.T) *pc {
	p := ready(t)
	pcapp.AppendAnchor(p.env.Files.Anchors(), time.Now(), wire.Anchor{Seq: 9, Hash: strings.Repeat("c", 64)})
	for _, d := range []string{"Chrome", "Edge"} {
		os.MkdirAll(filepath.Join(p.env.Files.Dir, d, "Default"), 0o755)
	}
	for _, f := range []string{"app.log", "app.log.1", "state.json", ".tmp-123"} {
		os.WriteFile(filepath.Join(p.env.Files.Dir, f), []byte("x"), 0o600)
	}
	os.MkdirAll(p.env.OldProgramDir, 0o755)
	os.WriteFile(filepath.Join(p.env.OldProgramDir, pcapp.ExeName), nil, 0o755)
	return p
}

func (p *pc) uninstall(u scriptUI) ResultPage {
	p.t.Helper()
	ui := p.script(u)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := Uninstall(ctx, p.env); err != nil {
		p.t.Fatal(err)
	}
	ui.cleared()
	if len(ui.results) == 0 {
		return ResultPage{}
	}
	return ui.results[len(ui.results)-1]
}

// gone checks that nothing of the app is on the PC.
func (p *pc) gone() {
	p.t.Helper()
	for _, f := range []string{p.env.ProgramDir, p.env.OldProgramDir, p.env.Files.Dir, filepath.Join(p.sys.desktop, "TidySafe.lnk"), filepath.Join(p.sys.programs, "TidySafe.lnk")} {
		if exists(f) {
			p.t.Errorf("left: %s", f)
		}
	}
	if p.sys.run != "" || len(p.sys.protocols) != 0 || p.sys.app != (AppEntry{}) || p.sys.traces == 0 || p.sys.cleared == 0 {
		p.t.Errorf("left in Windows: %+v", p.sys)
	}
}

// there checks that the app was not touched and runs.
func (p *pc) there() {
	p.t.Helper()
	if !exists(p.env.exe()) || !exists(p.env.Files.Key()) || !exists(p.env.Files.Anchors()) || p.sys.run == "" || p.sys.app == (AppEntry{}) {
		p.t.Error("something was removed")
	}
	if !p.sys.running && len(p.sys.started) == 0 {
		p.t.Error("the app was closed and not started again")
	}
}

func TestUninstallAll(t *testing.T) {
	p := used(t)
	os.WriteFile(filepath.Join(p.home, ".ssh", "config"), nil, 0o600)
	p.mac.script = play(removeAll...)
	anchors, _ := os.ReadFile(p.env.Files.Anchors())
	r := p.uninstall(scriptUI{choices: []int{2}, forms: []map[string]string{{"history": "yes"}}, passwords: []string{"pw"}, overviews: []error{nil}})
	if r.Kind != ResultDone || !slices.Equal(r.Kept, []string{"Documents: /Volumes/x"}) || !slices.Equal(r.Todo, []string{"Full Disk Access"}) || !strings.Contains(r.Save, "1. Full Disk Access") {
		t.Errorf("%+v", r)
	}
	p.gone()
	o := p.ui.overview[0]
	if o.Button != "Remove" || len(o.New) != 1 || len(o.Notes) != 1 {
		t.Errorf("overview %+v", o)
	}
	if f := p.ui.form[0]; !f.Careful || f.Fields[0].Value != "" || f.Fields[1].Value != "" {
		t.Errorf("page %+v", f)
	}
	want := []string{"write anchors.log", "write bin/tidysafe", "write uninstall.sh", "[app] " + strings.TrimSuffix(uninstallerCmd("--scope all --pc PC1 --history yes --tools no", ""), " ")}
	if got := p.mac.log(); !slices.Equal(got, want) {
		t.Errorf("commands\n got %q\nwant %q", got, want)
	}
	if string(p.mac.files["anchors.log"]) != string(anchors) {
		t.Error("anchors.log is not in the history")
	}
}

func TestUninstallOnlyPC(t *testing.T) {
	p := used(t)
	p.mac.script = play(revoke...)
	r := p.uninstall(scriptUI{choices: []int{1}, forms: []map[string]string{{}}, passwords: []string{"pw"}})
	if r.Kind != ResultDone || !strings.Contains(r.all(), "does not let this PC in") || strings.Contains(r.all(), "PowerShell") || len(p.ui.overview) != 0 {
		t.Errorf("%+v", r)
	}
	if got := p.mac.log(); len(got) != 2 || got[0] != "write uninstall.sh" || !strings.Contains(got[1], "--scope pc --pc PC1 ") {
		t.Errorf("commands %q", got)
	}
	p.gone()

	// Without the Mac: no password, and the last page says how to do it by hand.
	p = used(t)
	os.WriteFile(filepath.Join(p.env.Files.Dir, "mine.txt"), nil, 0o600)
	r = p.uninstall(scriptUI{choices: []int{1}, forms: []map[string]string{{"mac": ""}}})
	if r.Kind != ResultDone || !strings.Contains(r.Save, "--scope pc --pc PC1") || !strings.Contains(r.all(), "tidysafe-admin") || p.mac.logins != 0 {
		t.Errorf("%+v", r)
	}
	left, _ := os.ReadDir(p.env.Files.Dir)
	if len(left) != 1 || left[0].Name() != "mine.txt" || !strings.Contains(r.all(), "not TidySafe's") {
		t.Errorf("a file of the user: %v, %+v", left, r.Kept)
	}

	// Setup was never finished: there is no Mac to choose.
	p = used(t)
	os.Remove(p.env.Files.Config())
	if r = p.uninstall(scriptUI{forms: []map[string]string{{}}}); r.Kind != ResultDone || len(p.ui.choice) != 0 || len(p.ui.form[0].Fields) != 0 || strings.Contains(r.all(), "PowerShell") {
		t.Errorf("%+v", r)
	}
	p.gone()
}

// Every way to say no, or to fail before the end, leaves the app as it was.
func TestUninstallStops(t *testing.T) {
	at := func(n int, more ...string) func(Terminal, string) error {
		return play(append(slices.Clone(removeAll[:n]), more...)...)
	}
	all := func() scriptUI {
		return scriptUI{choices: []int{2}, forms: []map[string]string{{}}, passwords: []string{"pw"}, overviews: []error{nil}}
	}
	for _, c := range []struct {
		name   string
		ui     scriptUI
		script func(Terminal, string) error
		change func(p *pc)
		kind   ResultKind
		want   string
	}{
		{name: "cancel", ui: scriptUI{choices: []int{0}}},
		{name: "cancel the second page", ui: scriptUI{choices: []int{2}}},
		{name: "no password", ui: scriptUI{choices: []int{2}, forms: []map[string]string{{}}}},
		{name: "no in the overview", ui: scriptUI{choices: []int{2}, forms: []map[string]string{{}}, passwords: []string{"pw"}, overviews: []error{ErrCancelled}}, script: at(len(removeAll))},
		{name: "refused", ui: all(), script: play("hello\t1", "stop\tno\tThe settings cannot be read."), kind: ResultUnchanged, want: "The settings cannot be read."},
		{name: "on the way", ui: all(), script: at(6, "stop\tyes\tNot all documents could be moved."), kind: ResultIncomplete, want: "Not all documents"},
		{name: "lost", ui: all(), script: at(8, "lost"), kind: ResultLost, want: "not known how much"},
		{name: "something is left", ui: all(), script: at(12, "warn\tThis could not be deleted: /x", "done\tall\tno"), kind: ResultIncomplete, want: "/x"},
		{name: "the app stays open", ui: all(), change: func(p *pc) { p.sys.stays = true }, kind: ResultUnchanged, want: "Choose Quit"},
		{name: "no permission", ui: scriptUI{choices: []int{1}, forms: []map[string]string{{"mac": ""}}}, change: func(p *pc) { p.sys.noAdmin = true }, kind: ResultIncomplete, want: "choose Yes when Windows asks"},
		{name: "as administrator", change: func(p *pc) { p.sys.elevated = true }, kind: ResultUnchanged, want: "administrator"},
		{name: "wrong passwords", ui: scriptUI{choices: []int{2, 0}, forms: []map[string]string{{}}, passwords: []string{"a", "b", "c"}}, kind: ResultUnchanged, want: "Three passwords"},
		{name: "only this PC, the Mac refuses", ui: scriptUI{choices: []int{1, 0}, forms: []map[string]string{{}}, passwords: []string{"pw"}}, script: play("hello\t1", "step\trevoke", "warn\tstill there", "done\tpc\tno")},
	} {
		p := used(t)
		if p.mac.script = c.script; c.change != nil {
			c.change(p)
		}
		r := p.uninstall(c.ui)
		if (c.want == "") != (r.Title == "") || r.Kind != c.kind || !strings.Contains(r.all(), c.want) {
			t.Errorf("%s: %+v", c.name, r)
		}
		p.there()
	}
}

// Try again goes on without the questions, and without the Mac the user can remove this PC alone.
func TestUninstallAgain(t *testing.T) {
	p := used(t)
	n := 0
	p.mac.script = func(tm Terminal, nonce string) error {
		if n++; n == 1 {
			return play(append(slices.Clone(removeAll[:9]), "lost")...)(tm, nonce)
		}
		p.sys.noAdmin = n == 2
		return play(removeAll...)(tm, nonce)
	}
	r := p.uninstall(scriptUI{choices: []int{2}, forms: []map[string]string{{}}, passwords: []string{"pw", "pw"}, overviews: []error{nil, nil}, actions: []Action{ActionAgain}})
	if r.Kind != ResultIncomplete || len(p.ui.form) != 1 || !strings.Contains(r.all(), "Full Disk Access") || len(p.sys.started) != 0 {
		t.Errorf("no permission after the Mac is done: %+v, started %q", r, p.sys.started)
	}
	if p.sys.app == (AppEntry{}) {
		t.Error("without its entry in Windows the removal cannot be started again")
	}

	p = used(t)
	p.env.Login = func(context.Context, pcapp.Config, []byte) (Mac, error) { return nil, errors.New("timeout") }
	r = p.uninstall(scriptUI{choices: []int{2, 2}, forms: []map[string]string{{}}, passwords: []string{"pw"}})
	if r.Kind != ResultDone || !strings.Contains(r.all(), "still runs on the Mac") || !strings.Contains(r.Save, `ssh -t admin@10.10.10.10 "sudo bash ~/tidysafe-install/uninstall.sh"`) {
		t.Errorf("%+v", r)
	}
	p.gone()
}
