package pcsetup

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// uninstall is one run of Uninstall (§20.3.3, C146).
type uninstall struct {
	e      *Env // tracked, a new one for each try
	cfg    pcapp.Config
	hasMac bool // this PC knows its Mac and the admin user there

	chosen  bool // the questions are answered
	all     bool // the Mac and this PC
	mac     bool // something is to do on the Mac
	history bool
	tools   bool

	quit    bool // the running app was closed
	macDone bool
	kept    []string
	todo    []string
}

// Uninstall removes TidySafe in the maintenance window (§20.3.3): from this PC with its access on the Mac,
// or from the Mac and this PC. What a program cannot do stands on the last page.
func Uninstall(ctx context.Context, e *Env) error {
	if e.Sys.Elevated() {
		return ended(e.stopPage(ctx, "Start this without administrator rights", "TidySafe was started as administrator. What has to be removed belongs to your normal Windows user. Start it again from Windows, under Settings, Apps, Installed apps."))
	}
	u := &uninstall{}
	cfg, err := pcapp.LoadConfig(e.Files.Config())
	u.cfg, u.hasMac = cfg, err == nil && cfg.AdminUser != ""
	defer func() { // closed for the removal, which did not take place
		if u.quit && !u.macDone && exists(e.exe()) {
			e.Sys.Start(e.exe(), "run") //nolint:errcheck // it starts at the next logon
		}
	}()
	for {
		u.e = e
		if err := u.once(ctx); !errors.Is(err, errAgain) {
			return ended(err)
		}
	}
}

func (u *uninstall) once(ctx context.Context) error {
	if !u.chosen {
		if err := u.ask(ctx); err != nil {
			return err
		}
		u.chosen = true
	}
	steps, title := []InstallStep{{stepRemove, "Remove the app, its settings and its keys"}}, "Removing TidySafe"
	if u.mac {
		do := RevokeSteps
		if u.all {
			do = UninstallSteps
		}
		steps = slices.Concat([]InstallStep{{stepLogin, "Sign in to the Mac"}, {stepCopy, "Copy the uninstaller to the Mac"}}, do, steps)
	}
	u.e = u.e.tracked(title, steps)
	if u.mac && !u.macDone {
		if err := u.onMac(ctx); err != nil {
			return err
		}
	}
	return u.onPC(ctx)
}

// ask is what the user decides: first what to remove, then how.
func (u *uninstall) ask(ctx context.Context) error {
	e := u.e
	if u.hasMac {
		i, err := e.UI.Choose(ctx, ChoicePage{Title: "Remove TidySafe", Primary: -1, Cancel: 0, Buttons: []string{"Cancel", "Only this PC…", "The Mac and this PC…"}, Blocks: []Block{
			{Text: "Your documents are never deleted, whatever you choose."},
			{Kind: BlockFact, Name: "Only this PC", Text: "The app goes from this PC. TidySafe on the Mac goes on filing, and other PCs can still use it."},
			{Kind: BlockFact, Name: "The Mac and this PC", Text: "TidySafe goes completely. Nothing files your documents any more."}}})
		if err != nil || i == 0 {
			return errors.Join(ErrCancelled, err)
		}
		u.all = i == 2
	}
	const mac, history, tools = "mac", "history", "tools"
	page := FormPage{Title: "Remove TidySafe from this PC", Button: "Remove", Careful: true, Text: "Windows asks for the permission of an administrator to delete the program.",
		Blocks: []Block{{Text: "This removes the program, its settings and keys, its start at logon, its shortcuts and its entries in Windows. It also deletes anchors.log, with which this PC checks that the journal on the Mac was not changed."}}}
	switch {
	case u.all:
		page = FormPage{Title: "Remove TidySafe from the Mac and this PC", Button: "Next", Careful: true, Text: "Next, the Mac asks for your password and shows what will be removed. Nothing is removed before you agree there.",
			Blocks: []Block{{Text: "This removes the programs, settings, keys, hidden users, access rights and the language model."},
				{Kind: BlockWarning, Text: "It also deletes the journal, the only record of what TidySafe filed, and when. This cannot be undone."},
				{Text: "Documents that are not filed yet are moved to a folder beside your archive."}},
			Fields: []FormField{{ID: history, Label: "Save the history first, in a folder on the Mac (journal, rules, settings)", Box: true},
				{ID: tools, Label: "Also remove Ollama, Poppler and Tesseract, if no other program needs them", Box: true}}}
	case u.hasMac:
		page.Fields = []FormField{{ID: mac, Label: "Also take away this PC's access on the Mac (asks for the Mac password)", Box: true, Value: "yes"}}
	}
	v, err := e.UI.Form(ctx, page)
	if err != nil {
		return err
	}
	u.mac = u.all || v[mac] == "yes"
	u.history, u.tools = v[history] == "yes", v[tools] == "yes"
	return nil
}

// closeApp closes the running app; it would only report that the Mac is gone.
func (u *uninstall) closeApp(ctx context.Context) error {
	if !u.e.Sys.InstanceRunning() {
		return nil
	}
	if u.e.quitApp() {
		u.quit = true
		return nil
	}
	a, err := u.e.UI.Result(ctx, ResultPage{Kind: ResultUnchanged, Title: "TidySafe is still open", Again: "Try again",
		Text: []string{"Choose Quit in its menu in the tray, then try again."}})
	return again(a == ActionAgain, err)
}

// onMac runs uninstall.sh. Without the Mac the user may go on with this PC alone.
func (u *uninstall) onMac(ctx context.Context) error {
	e := u.e
	why := "To take away the access of this PC, TidySafe needs your Mac password."
	if u.all {
		why = "To remove TidySafe from the Mac, it needs your Mac password."
	}
	m, pw, err := e.signIn(ctx, u.cfg, why)
	if errors.Is(err, errStop) {
		return u.withoutMac(ctx, "TidySafe could not sign in to the Mac.")
	}
	if err != nil {
		return err
	}
	defer m.Close()
	defer clear(pw)
	if err := u.closeApp(ctx); err != nil {
		return err
	}
	r := &installRun{e: e, overview: u.overview}
	r.stopText = "What is removed already stays removed. You can run it again to continue. Your documents are not deleted."
	files, options := []string{"uninstall.sh"}, "--scope pc --pc "+pcName(e.Computer)
	if u.all {
		word := map[bool]string{true: "yes", false: "no"}
		files = append(files, "bin/tidysafe")
		options = "--scope all --pc " + pcName(e.Computer) + " --history " + word[u.history] + " --tools " + word[u.tools]
	}
	r.command = func(nonce string) string { return uninstallerCmd(options, nonce) }
	r.copy = func(ctx context.Context, m Mac) error {
		if u.history {
			b, err := os.ReadFile(e.Files.Anchors())
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("%w: anchors.log cannot be read: %v", errKitWrite, err)
			}
			if err == nil {
				if err := macWrite(ctx, m, "anchors.log", b); err != nil {
					return err
				}
			}
		}
		return e.copyFiles(ctx, m, slices.DeleteFunc(slices.Clone(kitFiles), func(f kitFile) bool { return !slices.Contains(files, f.name) }))
	}
	e.track.page.StopTitle = "Stop the removal?"
	err = r.run(ctx, m, pw)
	if errors.Is(err, ErrCancelled) {
		return err
	}
	clean := err == nil && r.signed // done, and nothing is left
	switch {
	case clean:
		u.macDone, u.kept, u.todo = true, r.kept, r.todo
		return nil
	case !u.all:
		return u.withoutMac(ctx, strings.Join(append([]string{r.reason}, r.warnings...), " "))
	}
	p := ResultPage{Kind: ResultIncomplete, Title: "TidySafe is not removed completely", Text: []string{r.reason}, Kept: r.kept, Details: r.details(), Again: "Try again"}
	switch {
	case err == nil:
		p.Text, p.Notes = []string{"Something is left on the Mac. Try again; if it stays, the details say why."}, r.warnings
	case r.lost:
		p.Kind, p.Title = ResultLost, "The connection to the Mac was lost"
		p.Text = []string{"It is not known how much was removed. Try again continues."}
	case !r.began:
		p.Kind, p.Title = ResultUnchanged, "Nothing was removed"
	}
	p.Text = append(p.Text, "No document was deleted. TidySafe on this PC is still there.")
	a, err := e.UI.Result(ctx, p)
	return again(a == ActionAgain, err)
}

// overview is what the script says it will do.
func (u *uninstall) overview(plan []Event) OverviewPage {
	p := planPage("Remove TidySafe from the Mac and this PC", []Fact{{"Mac", u.cfg.Host}}, plan)
	p.Text, p.Button = "Your documents are not deleted. Afterwards TidySafe is removed from this PC too.", "Remove"
	return p
}

// withoutMac asks whether to go on with this PC alone; nil means yes.
func (u *uninstall) withoutMac(ctx context.Context, reason string) error {
	text := "This PC can be removed without it. Then its access stays on the Mac until you take it away there; the last page says how. The key for it is deleted here in any case."
	if u.all {
		text = "TidySafe can be removed from this PC alone. Then it goes on running on the Mac; the last page says how to remove it there."
	}
	i, err := u.e.UI.Choose(ctx, ChoicePage{Title: "The Mac was not changed as wanted", Primary: 1, Cancel: 0, Buttons: []string{"Cancel", "Try again", "Remove only from this PC"},
		Blocks: []Block{{Kind: BlockWarning, Text: strings.TrimSpace(reason)}, {Text: text}}})
	switch {
	case err != nil:
		return err
	case i == 1:
		return errAgain
	case i != 2:
		return ErrCancelled
	}
	u.mac = false
	return nil
}

// onPC removes the app and shows the last page.
func (u *uninstall) onPC(ctx context.Context) error {
	e := u.e
	if err := u.closeApp(ctx); err != nil {
		return err
	}
	devHost := u.hasMac && sshConfigHost(filepath.Join(e.Home, ".ssh", "config"), u.cfg.AdminHost).host != ""
	for {
		e.track.Begin(stepRemove)
		err := e.remove()
		if err == nil {
			break
		}
		a, rerr := e.UI.Result(ctx, ResultPage{Kind: ResultIncomplete, Title: "TidySafe is not removed from this PC completely", Again: "Try again",
			Text: append([]string{"This is left:"}, strings.Split(err.Error(), "\n")...), Kept: u.kept, Todo: u.todo})
		if rerr != nil || a != ActionAgain {
			return ended(rerr)
		}
	}
	e.track.Done()
	p := ResultPage{Kind: ResultDone, Title: "TidySafe is removed", Kept: slices.Clone(u.kept), Todo: slices.Clone(u.todo)}
	switch {
	case u.macDone && u.all:
		p.Done = append(p.Done, "Nothing of TidySafe is left on the Mac, except what stands below.")
	case u.macDone:
		p.Done = append(p.Done, "The Mac does not let this PC in any more.")
	}
	p.Done = append(p.Done, "The app, its settings, its keys and its entries in Windows are removed from this PC.")
	if !u.macDone && u.hasMac {
		p.Title = "TidySafe is removed from this PC"
		login := "ssh -t " + u.cfg.AdminUser + "@" + u.cfg.Host
		if u.all {
			p.Todo = append(p.Todo, "TidySafe still runs on the Mac. To remove it there, enter this in PowerShell; it asks for the Mac password: "+login+` "sudo bash ~/tidysafe-install/uninstall.sh"`)
		} else {
			p.Todo = append(p.Todo, "The Mac still knows this PC. To take its access away, enter this in PowerShell; it asks for the Mac password: "+login+` "sudo bash ~/tidysafe-install/uninstall.sh --scope pc --pc `+pcName(e.Computer)+`"`)
		}
	}
	if exists(e.Files.Dir) {
		p.Kept = append(p.Kept, "This folder has files that are not TidySafe's: "+e.Files.Dir)
	}
	if samePath(filepath.Dir(e.Self), e.ProgramDir) {
		p.Kept = append(p.Kept, "This window is the last copy of the program. Windows deletes it at its next start.")
	}
	if devHost {
		p.Todo = append(p.Todo, "The SSH login "+u.cfg.AdminHost+" of this PC stays, because the app did not make it. Its entry is in "+filepath.Join(e.Home, ".ssh", "config")+".")
	}
	if len(p.Kept)+len(p.Todo) > 0 {
		p.Save = p.text()
	}
	_, err := e.UI.Result(ctx, p)
	return err
}

// text is the page for Save as text….
func (p ResultPage) text() string {
	var b strings.Builder
	b.WriteString(p.Title + "\n\n")
	for _, t := range p.Done {
		b.WriteString("- " + t + "\n")
	}
	if len(p.Kept) > 0 {
		b.WriteString("\nWhat stays\n\n")
		for _, t := range p.Kept {
			b.WriteString("- " + t + "\n")
		}
	}
	if len(p.Todo) > 0 {
		b.WriteString("\nWhat you can do yourself\n\n")
		for i, t := range p.Todo {
			fmt.Fprintf(&b, "%d. %s\n", i+1, t)
		}
	}
	return b.String()
}

// remove deletes everything of the app on this PC: the program, its entries in Windows and its data
// folder. A file in it that is not the app's stays, with the folder. It can be run again after an error.
func (e *Env) remove() error {
	// The program first: without the permission everything stays as it is.
	var errs []error
	if exists(e.ProgramDir) {
		switch err := e.Sys.RemoveProgram(); {
		case errors.Is(err, ErrNoAdmin):
			return errors.New("the program and everything that belongs to it: Windows did not get the permission to delete the program. Try again and choose Yes when Windows asks")
		case err != nil:
			errs = append(errs, fmt.Errorf("the program in %s: %w", e.ProgramDir, err))
		}
	}
	failed := func(what string, err error) {
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("%s: %w", what, err))
		}
	}
	failed("an earlier copy of the program in "+e.OldProgramDir, e.deleteOld())
	// Before the shortcuts go: the notification center finds TidySafe by its app ID (§20.7.4).
	e.Sys.ClearNotifications() //nolint:errcheck // they go away by themselves
	failed("the start at logon", e.Sys.DeleteRunEntry())
	for _, name := range append([]string{pcapp.ProtocolOpen}, pcapp.OldProtocols...) {
		failed("the link "+name, e.Sys.DeleteProtocol(name))
	}
	desktop, programs, err := e.Sys.Folders()
	failed("the shortcuts", err)
	if err == nil {
		for _, d := range []string{desktop, programs} {
			failed("a shortcut", os.Remove(filepath.Join(d, pcapp.ShortcutName)))
		}
	}
	failed("the settings of Windows for TidySafe", e.Sys.DeleteTraces())

	f := e.Files
	own := []string{f.Key(), f.PubKey(), f.Token(), f.Config(), f.State(), f.Log(), f.Log() + ".1", f.Anchors()}
	tmp, _ := filepath.Glob(filepath.Join(f.Dir, ".tmp-*")) // of an interrupted write
	for _, p := range append(own, tmp...) {
		failed("a file", os.Remove(p))
	}
	if err := f.DeleteProfiles(); err != nil {
		errs = append(errs, fmt.Errorf("the browser data of an earlier version could not be deleted completely: close its TidySafe window, then try again (%w)", err))
	}
	os.Remove(f.Dir)    // only if it is empty
	if len(errs) == 0 { // last: with it the user can start the removal again
		failed("the entry in the list of installed apps", e.Sys.DeleteAppEntry())
	}
	return errors.Join(errs...)
}

// Diag runs the connection test over its own SSH connection; it works while the app runs.
func Diag(ctx context.Context, e *Env) error {
	cfg, err := pcapp.LoadConfig(e.Files.Config())
	if err != nil {
		return fmt.Errorf("%w: run setup", err)
	}
	p := e.Sys.Protector()
	key, err := pcapp.LoadKey(p, e.Files.Key())
	if err != nil {
		return fmt.Errorf("%w: run setup", err)
	}
	token, err := pcapp.LoadToken(p, e.Files.Token())
	if err != nil {
		return fmt.Errorf("%w: run setup", err)
	}
	e.printf("Mac %s, port %d on the Mac\n", cfg.SSHAddr(), cfg.UIPort)
	seq, _, err := ConnectionTest(ctx, e.dialer(cfg, key), cfg, token)
	if err != nil {
		return err
	}
	e.printf("Connection OK (seq %d)\n", seq)
	return nil
}

// Status prints what is installed and the last state of the app from app.log; no secrets.
func Status(e *Env) {
	e.printf("TidySafe PC app, %s (%s)\n", e.versionText(e.Version), e.Version)
	e.printf("program:  %s", e.exe())
	if !exists(e.exe()) {
		e.printf(" (not installed)")
	}
	e.printf("\nrunning:  %v\n", e.Sys.InstanceRunning())
	e.printf("data:     %s\n", e.Files.Dir)
	cfg, err := pcapp.LoadConfig(e.Files.Config())
	if err != nil {
		e.printf("config:   %v\n", err)
	} else {
		fp := "?"
		if k, err := cfg.HostPublicKey(); err == nil {
			fp = ssh.FingerprintSHA256(k)
		}
		e.printf("config:   Mac %s, port %d on the Mac, host key %s, notifications %v, open at logon %v\n",
			cfg.SSHAddr(), cfg.UIPort, fp, cfg.ShowNotifications, cfg.OpenAtLogon)
	}
	p := e.Sys.Protector()
	if _, err := pcapp.LoadKey(p, e.Files.Key()); err != nil {
		e.printf("key:      %v\n", err)
	} else {
		e.printf("key:      readable\n")
	}
	if _, err := pcapp.LoadToken(p, e.Files.Token()); err != nil {
		e.printf("token:    %v\n", err)
	} else {
		e.printf("token:    readable\n")
	}
	if st, ok := pcapp.LoadState(e.Files.State()); ok {
		e.printf("poller:   last seq %d, active %s\n", st.LastSeq, strings.Join(st.Attention, ", "))
	}
	if s := lastLogLines(e.Files.Log(), 5); s != "" {
		e.printf("app.log (last lines):\n%s", s)
	}
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func lastLogLines(path string, n int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		lines = append(lines, sc.Text())
		if len(lines) > n {
			lines = lines[1:]
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "  " + strings.Join(lines, "\n  ") + "\n"
}
