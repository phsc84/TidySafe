package pcsetup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/phsc84/tidysafe/internal/pcapp"
)

// Setup: address and identity of the Mac, the SSH key, and handing the key over (§20.3).

// askMac is the page Your Mac.
func (e *Env) askMac(ctx context.Context, cfg *pcapp.Config, def sshDefaults, fresh bool) error {
	p := FormPage{Title: "Your Mac", Text: "TidySafe connects to the Mac on which your documents are filed.", Button: "Next",
		Note: "The address and the key of the Mac are saved on this PC once you have confirmed that it is your Mac."}
	if fresh {
		p.Fields = append(p.Fields, FormField{ID: "host", Label: "Address", Value: def.host, Hint: "The IP address or the name of the Mac, e.g. 192.168.1.20",
			Check: func(v string) string {
				c := *cfg
				c.Host = v
				var ce *pcapp.ConfigError
				if errors.As(c.Validate(), &ce) && ce.Key == "host" {
					return "This is not an address. Enter an IP address or a name without spaces."
				}
				return ""
			}})
	}
	p.Fields = append(p.Fields, FormField{ID: "user", Label: "User", Value: def.user, Hint: "The short name of your administrator on the Mac. Terminal on the Mac shows it with: whoami",
		Check: func(v string) string {
			if !pcapp.AdminUserRe.MatchString(v) {
				return "This is not a short name. It has small letters and digits, no spaces."
			}
			return ""
		}})
	v, err := e.UI.Form(ctx, p)
	if err != nil {
		return err
	}
	if fresh {
		cfg.Host = v["host"]
	}
	cfg.AdminUser = v["user"]
	return nil
}

const fingerprintCmd = "ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub"

// hostKey compares the key the Mac presents with the pinned one (§20.3 step 3, C81, C112). A key is
// trusted only after the user has compared its fingerprint at the Mac; never on first use.
func (r *setupRun) hostKey(ctx context.Context, cfg *pcapp.Config, pinned ssh.PublicKey, kh []byte, khPath string) error {
	e := r.e
	scan := e.Scan
	if scan == nil {
		scan = ScanHostKey
	}
	e.track.Begin(stepScan)
	k, err := scan(ctx, cfg.SSHAddr())
	switch {
	case err != nil && pinned == nil:
		return again(e.unreachablePage(ctx, *cfg, err), nil)
	case err != nil: // the connection test says what is wrong
		e.track.Warn("No answer")
		return nil
	case pinned != nil && bytes.Equal(pinned.Marshal(), k.Marshal()):
		e.track.End()
		return nil
	}
	p := ChoicePage{Title: "Is this your Mac?", Primary: -1, Cancel: -1, Buttons: []string{"They differ", "Both are the same"}}
	if pinned == nil {
		p.Blocks = []Block{{Text: "The Mac at " + cfg.Host + " shows this fingerprint:"}, {Kind: BlockMono, Text: groups(k)}}
	} else {
		p.Title = "The Mac's identity has changed"
		p.Blocks = []Block{
			{Kind: BlockWarning, Text: "The Mac at " + cfg.Host + " shows another key than the one this PC knows. That is expected after the Mac was reinstalled or replaced. Otherwise somebody may be between this PC and the Mac."},
			{Text: "Known until now:"}, {Kind: BlockMono, Text: groups(pinned)},
			{Text: "Shown by the Mac now:"}, {Kind: BlockMono, Text: groups(k)}}
	}
	p.Blocks = append(p.Blocks, Block{Text: "Compare it with the fingerprint at the Mac itself, not over the network. Open Terminal there and enter:"},
		Block{Kind: BlockCode, Text: fingerprintCmd}, Block{Text: "Are both the same? The spaces are only there to make reading easier."})
	i, err := e.UI.Choose(ctx, p)
	if err != nil {
		return err
	}
	if i != 1 {
		text := "This may not be your Mac. Check the address, then start setup again. Nothing was sent to it."
		if pinned != nil {
			text = "The new key was not accepted, so the connection stays blocked. If the Mac was not reinstalled or replaced, find out what is between this PC and the Mac."
		}
		return e.stopPage(ctx, "This PC does not connect to this Mac", text)
	}
	e.track.End()
	cfg.HostKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
	if _, err := FindHostKey(kh, cfg.Host, cfg.SSHPort); err == nil { // OpenSSH knows the Mac: keep it in step
		if err := pcapp.WriteFileAtomic(khPath, ReplaceKnownHost(kh, cfg.Host, cfg.SSHPort, k)); err != nil {
			return r.failed(ctx, "The new key could not be saved", sentence(err.Error()))
		}
	}
	return nil
}

// groups is a fingerprint in groups of four, so that it can be compared by eye.
func groups(k ssh.PublicKey) string {
	name, sum, _ := strings.Cut(ssh.FingerprintSHA256(k), ":")
	out := []string{name + ":"}
	for g := range slices.Chunk([]byte(sum), 4) {
		out = append(out, string(g))
	}
	return strings.Join(out, " ")
}

// sshDefaults is what ~/.ssh/config says about the admin host (a PC set up before C112).
type sshDefaults struct {
	host, user string
	port       int
}

// sshConfigHost reads HostName, User and Port of a Host block of an OpenSSH config file. It runs
// no program (§5.1); what it cannot read is left empty.
func sshConfigHost(path, alias string) sshDefaults {
	var d sshDefaults
	b, err := os.ReadFile(path)
	if err != nil {
		return d
	}
	in := false
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(strings.ReplaceAll(l, "=", " "))
		if len(f) < 2 || strings.HasPrefix(f[0], "#") {
			continue
		}
		switch strings.ToLower(f[0]) {
		case "host", "match":
			in = strings.EqualFold(f[0], "host") && slices.Contains(f[1:], alias)
		case "hostname":
			if in && d.host == "" {
				d.host = f[1]
			}
		case "user":
			if in && d.user == "" {
				d.user = f[1]
			}
		case "port":
			if in && d.port == 0 {
				d.port, _ = strconv.Atoi(f[1])
			}
		}
	}
	return d
}

// --- Step 4: the key ---

// loadKey loads the key of this PC or makes a new one, which is stored only when the Mac gets it: a
// setup that is cancelled leaves the old one.
func (r *setupRun) loadKey(ctx context.Context) error {
	if r.newKey {
		return nil // a second try
	}
	if !r.o.NewKey {
		k, err := pcapp.LoadKey(r.e.Sys.Protector(), r.e.Files.Key())
		if err == nil {
			r.key = k
			return nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			i, cerr := r.e.UI.Choose(ctx, ChoicePage{Title: "The key of this PC cannot be read", Primary: 1, Cancel: -1, Buttons: []string{"Cancel", "Make a new key"},
				Blocks: []Block{{Text: "Windows protects the key for your user. It cannot be read after the user's profile was restored or its password was reset. A new key replaces it here and on the Mac."}}})
			if cerr != nil || i != 1 {
				return errors.Join(ErrCancelled, cerr)
			}
		}
	}
	k, err := pcapp.NewKey()
	r.key, r.newKey = k, true
	return err
}

func (r *setupRun) storeKey() ([]byte, error) {
	e := r.e
	line, err := pcapp.PublicLine(r.key, "tidysafe-pc@"+pcName(e.Computer))
	if err != nil {
		return nil, err
	}
	if r.newKey {
		if err := pcapp.SaveKey(e.Sys.Protector(), e.Files.Key(), r.key); err != nil {
			return nil, err
		}
		r.newKey, r.o.NewKey, r.changed = false, false, true
	}
	pub := []byte(line + "\n")
	return pub, pcapp.WriteFileAtomic(e.Files.PubKey(), pub)
}

// --- Steps 6 and 7: hand-over and token (a maintenance run, §20.3.1) ---

// handOver signs in to the Mac, leaves the key and the wish for a token there, runs the installer and
// fetches the token. other is the version on the Mac if there is nothing to do but update it: then
// Cancel leaves the Mac as it is and setup goes on. done: the last page was shown.
func (r *setupRun) handOver(ctx context.Context, other string) (done bool, err error) {
	e := r.e
	skip := func() (bool, error) {
		if other == "" {
			return false, ErrCancelled
		}
		r.notes = append(r.notes, "TidySafe on the Mac has another version ("+e.versionText(other)+"). Update the Mac… in the TidySafe menu of the tray updates it.")
		return false, nil
	}
	why := "Setup connects this PC with TidySafe on the Mac, and installs TidySafe there. For that it needs your Mac password."
	if other != "" {
		why = "TidySafe on the Mac has another version than this app. To update it, setup needs your Mac password. Cancel leaves the Mac as it is."
	}
	m, pw, err := e.signIn(ctx, r.cfg, why)
	if errors.Is(err, ErrCancelled) {
		return skip()
	} else if err != nil {
		return false, err
	}
	s := &macSession{e: e, cfg: r.cfg, m: m} // the first settings may take a while
	defer s.close()
	defer clear(pw)
	e.track.Begin(stepCopy)
	fail := func(title string, err error) (bool, error) {
		return true, r.failed(ctx, title, sentence(err.Error()))
	}
	const notPrepared = "The Mac could not be prepared"
	if !r.accepted {
		pub, err := r.storeKey()
		if err != nil {
			return fail("The key of this PC could not be saved", err)
		}
		if err := macWrite(ctx, m, "pc-tunnel.pub", pub); err != nil {
			return fail(notPrepared, err)
		}
	}
	if r.token == "" {
		if err := e.wantToken(ctx, m); err != nil {
			return fail(notPrepared, err)
		}
	}
	if _, err := m.Output(ctx, macPolicyCmd, nil); err != nil { // nothing in force: the first installation
		var ce *CommandError
		if !errors.As(err, &ce) {
			return fail(notPrepared, err)
		}
		if err := s.firstSettings(ctx); errors.Is(err, ErrCancelled) || errors.Is(err, errStop) {
			return false, err
		} else if err != nil {
			return fail(notPrepared, err)
		}
	}
	m = s.m
	mac := macVersion(ctx, m)
	ir := &installRun{e: e, settings: "in-force",
		overview: func(plan []Event) OverviewPage { return e.versionPage(mac, plan) }}
	err = ir.run(ctx, m, pw)
	if errors.Is(err, ErrCancelled) {
		return skip()
	}
	if err != nil {
		a, err := e.failedPage(ctx, m, ir)
		return true, again(a, err)
	}
	p := e.track
	p.Begin(stepTest)
	if r.token == "" {
		if err := r.fetchToken(ctx, m); err != nil {
			return fail("This PC is not connected yet", err)
		}
	}
	if _, err := e.waitConnection(ctx, r.cfg, r.key, r.token); err != nil {
		return fail("TidySafe is installed on the Mac, but this PC cannot connect", err)
	}
	p.OK("Connected")
	r.accepted = true
	return true, r.finish(ctx, ir)
}

// firstSettings copies TidySafe to the Mac and lets the user fill in the settings of the example, before
// the installer runs (§20.3 step 6, GUIDE-install A8).
func (s *macSession) firstSettings(ctx context.Context) error {
	e := s.e
	if err := e.copyKitQuiet(ctx, s.m); err != nil {
		return err
	}
	cur, err := s.m.Output(ctx, macPolicyHereCmd, nil)
	if err != nil {
		return err
	}
	e.track.End()
	ed := &editor{s: s, check: kitPolicyCheckCmd}
	check := func(ctx context.Context, text string) EditAnswer {
		a := ed.checkText(ctx, text)
		if a.Good {
			a.Text = "No problems found."
		}
		return a
	}
	return e.UI.Edit(ctx, EditPage{Title: "Settings for TidySafe", Button: "Next", Content: string(cur), Check: check,
		Text:  "This is the example. Enter your folders under paths, your accounts, payment methods and client numbers, and where each category is filed. Leave the mode at dry_run: TidySafe then only shows what it would do. The installer fills in what the Mac knows.",
		Above: "You can change all of this later with Edit Mac settings…",
		Save: func(ctx context.Context, text string) EditAnswer {
			if a := check(ctx, text); !a.Good {
				return a
			}
			if err := s.do(ctx, func(m Mac) error { return macWrite(ctx, m, "policy.yaml", []byte(text)) }); err != nil {
				return ed.failed(err)
			}
			return EditAnswer{Done: true}
		}})
}
