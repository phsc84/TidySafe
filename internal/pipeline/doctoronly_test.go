package pipeline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/config"
)

const testAppH = `# Tunnel-only account for the PC
Match User tidysafe-tunnel
    AuthenticationMethods publickey
    PasswordAuthentication no
    KbdInteractiveAuthentication no
    PubkeyAuthentication yes
    AllowTcpForwarding local
    PermitOpen 127.0.0.1:8484
    PermitListen none
    GatewayPorts no
    X11Forwarding no
    AllowAgentForwarding no
    AllowStreamLocalForwarding no
    PermitTunnel no
    PermitTTY no
    PermitUserRC no
    ClientAliveInterval 30
    ClientAliveCountMax 3
    ForceCommand /usr/bin/false
`

const testKeyLine = `restrict,port-forwarding,permitopen="127.0.0.1:8484",command="/usr/bin/false" ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample tidysafe-pc@PC`

// sshTree writes a Mac SSH setup below a temp root; files maps slash paths to content.
func sshTree(t *testing.T, files map[string]string) string {
	t.Helper()
	requireUnix(t) // owner and mode bits
	rootOwner = uint32(os.Getuid())
	t.Cleanup(func() { rootOwner = 0 })
	root := t.TempDir()
	base := map[string]string{
		sshdMainConfig:                     "Include /etc/ssh/sshd_config.d/*\nUsePAM yes\n",
		sshdTidySafeConfig:                 testAppH,
		tunnelKeys:                         testKeyLine + "\n",
		sshdIncludeDir + "/100-macos.conf": "UsePAM yes\nAcceptEnv LANG LC_*\n",
	}
	for k, v := range files {
		base[k] = v
	}
	for p, c := range base {
		if c == "-" {
			continue // left out
		}
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func s14(t *testing.T, root string) CheckResult {
	t.Helper()
	p := &config.Policy{}
	p.UI.Bind = "127.0.0.1:8484"
	return DoctorOnlyChecks(DoctorEnv{Policy: p, Root: root})[0]
}

func TestS14Tunnel(t *testing.T) {
	cases := []struct {
		name   string
		files  map[string]string
		status string
		detail string
	}{
		{"complete", nil, CheckOK, "1 PC key(s)"},
		{"no PC yet", map[string]string{tunnelKeys: "-"}, CheckSkip, "no PC paired"},
		{"key without prefix", map[string]string{tunnelKeys: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample pc\n"}, CheckWarn, "restriction prefix"},
		{"prefix for another port", map[string]string{tunnelKeys: strings.Replace(testKeyLine, "8484", "9000", 1) + "\n"}, CheckWarn, "restriction prefix"},
		{"empty keys", map[string]string{tunnelKeys: "# none\n"}, CheckWarn, "has no key"},
		{"forwarding opened", map[string]string{sshdTidySafeConfig: strings.Replace(testAppH, "AllowTcpForwarding local", "AllowTcpForwarding yes", 1)}, CheckWarn, "allowtcpforwarding"},
		{"tty allowed", map[string]string{sshdTidySafeConfig: strings.Replace(testAppH, "PermitTTY no", "PermitTTY yes", 1)}, CheckWarn, "permittty"},
		{"first value wins", map[string]string{sshdTidySafeConfig: strings.Replace(testAppH, "    PermitTTY no", "    PermitTTY yes\n    PermitTTY no", 1)}, CheckWarn, "permittty"},
		{"no keepalive", map[string]string{sshdTidySafeConfig: strings.Replace(testAppH, "    ClientAliveInterval 30\n", "", 1)}, CheckWarn, "ClientAliveInterval"},
		{"other user", map[string]string{sshdTidySafeConfig: strings.Replace(testAppH, "Match User tidysafe-tunnel", "Match User someone", 1)}, CheckWarn, "no Match User"},
		{"config missing", map[string]string{sshdTidySafeConfig: "-"}, CheckWarn, "no such file"},
		{"no include", map[string]string{sshdMainConfig: "UsePAM yes\n"}, CheckWarn, "no Include line"},
		{"drop-in with Match", map[string]string{sshdIncludeDir + "/050-x.conf": "Match all\n    PermitTTY yes\n"}, CheckWarn, "Match block"},
		{"key=value form", map[string]string{sshdTidySafeConfig: strings.Replace(testAppH, "PermitTTY no", "PermitTTY=no", 1)}, CheckOK, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := s14(t, sshTree(t, c.files))
			if r.Status != c.status || !strings.Contains(r.Detail, c.detail) || r.OnFail != OnWarning {
				t.Errorf("got %s %q, want %s containing %q", r.Status, r.Detail, c.status, c.detail)
			}
		})
	}
}

func TestS14Permissions(t *testing.T) {
	root := sshTree(t, nil)
	other := filepath.Join(root, filepath.FromSlash(sshdIncludeDir), "050-x.conf")
	if err := os.Mkdir(other, 0o755); err != nil { // cannot be read, also for root
		t.Fatal(err)
	}
	if r := s14(t, root); r.Status != CheckWarn || !strings.Contains(r.Detail, "not known") {
		t.Errorf("another file that cannot be read: %s %q", r.Status, r.Detail)
	}
	if err := os.Remove(other); err != nil {
		t.Fatal(err)
	}
	k := filepath.Join(root, filepath.FromSlash(tunnelKeys))
	if err := os.Chmod(k, 0o666); err != nil {
		t.Fatal(err)
	}
	if r := s14(t, root); r.Status != CheckWarn || !strings.Contains(r.Detail, "writable by group or others") {
		t.Errorf("world-writable keys: %s %q", r.Status, r.Detail)
	}
	if err := os.Chmod(k, 0o644); err != nil {
		t.Fatal(err)
	}
	rootOwner = uint32(os.Getuid()) + 1
	if r := s14(t, root); r.Status != CheckWarn || !strings.Contains(r.Detail, "not root") {
		t.Errorf("wrong owner: %s %q", r.Status, r.Detail)
	}
	rootOwner = uint32(os.Getuid())
	if err := os.Remove(k); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "elsewhere"), k); err != nil {
		t.Fatal(err)
	}
	if r := s14(t, root); r.Status != CheckWarn || !strings.Contains(r.Detail, "not a regular file") {
		t.Errorf("symlinked keys: %s %q", r.Status, r.Detail)
	}
}

func TestS15Ingest(t *testing.T) {
	requireUnix(t)
	home := t.TempDir()
	source := filepath.Join(home, "Library", "Mobile Documents", "com~apple~CloudDocs", "tidysafe-upload")
	inbox := filepath.Join(t.TempDir(), "inbox")
	plist := filepath.Join(home, "Library", "LaunchAgents", IngestAgentLabel+".plist")
	for _, d := range []string{source, inbox, filepath.Dir(plist)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(plist, []byte("<plist/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := &config.Policy{}
	p.UI.Bind = "127.0.0.1:8484"
	p.Ingest.Enabled, p.Ingest.Source, p.Ingest.DoneSubdir = true, source, "_ingested"
	p.Paths.Inbox = inbox
	running := &IngestStatus{Running: true, SourceOK: true}
	s15 := func(env DoctorEnv) CheckResult {
		env.Policy, env.Root = p, t.TempDir()
		return DoctorOnlyChecks(env)[1]
	}
	check := func(name string, r CheckResult, status, detail string) {
		t.Helper()
		if r.Status != status || !strings.Contains(r.Detail, detail) {
			t.Errorf("%s: got %s %q, want %s containing %q", name, r.Status, r.Detail, status, detail)
		}
	}
	check("ok", s15(DoctorEnv{Home: home, DaemonUp: true, Ingest: running}), CheckOK, "agent running")
	check("daemon user", s15(DoctorEnv{Home: t.TempDir(), DaemonUp: true, Ingest: running}), CheckSkip, "run as the admin user")
	check("daemon down", s15(DoctorEnv{Home: home}), CheckOK, "did not answer")
	check("agent silent", s15(DoctorEnv{Home: home, DaemonUp: true, Ingest: &IngestStatus{SourceOK: true}}), CheckWarn, "launchctl print")
	check("source unreadable by agent", s15(DoctorEnv{Home: home, DaemonUp: true, Ingest: &IngestStatus{Running: true}}), CheckWarn, "cannot read")
	check("agent blocked", s15(DoctorEnv{Home: home, DaemonUp: true, Ingest: &IngestStatus{Running: true, SourceOK: true, Blocked: true}}), CheckWarn, "other folders")
	check("daemon has ingest off", s15(DoctorEnv{Home: home, DaemonUp: true}), CheckWarn, "reports ingest as off")
	// The admin user's ~/Library is private: as the daemon user the plist cannot be seen (C88).
	if os.Getuid() != 0 {
		la := filepath.Dir(plist)
		if err := os.Chmod(la, 0); err != nil {
			t.Fatal(err)
		}
		check("plist not visible", s15(DoctorEnv{Home: home, DaemonUp: true, Ingest: running, UID: 450}), CheckSkip, "not checked as uid 450: run doctor as the admin user")
		if err := os.Chmod(la, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.Mkdir(filepath.Join(source, "_ingested"), 0o555); err != nil {
		t.Fatal(err)
	}
	check("done folder read-only", s15(DoctorEnv{Home: home, DaemonUp: true, Ingest: running}), CheckWarn, "_ingested/")
	if err := os.Chmod(filepath.Join(source, "_ingested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(inbox, 0o555); err != nil {
		t.Fatal(err)
	}
	check("inbox read-only", s15(DoctorEnv{Home: home, DaemonUp: true, Ingest: running}), CheckWarn, "inbox is not writable")
	if err := os.Chmod(inbox, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(plist); err != nil {
		t.Fatal(err)
	}
	check("no plist", s15(DoctorEnv{Home: home, DaemonUp: true, Ingest: running}), CheckWarn, "is missing")
	if err := os.RemoveAll(source); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plist, []byte("<plist/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	check("no source", s15(DoctorEnv{Home: home, DaemonUp: true, Ingest: running}), CheckWarn, "not readable")
	p.Ingest.Enabled = false
	check("off", s15(DoctorEnv{Home: home}), CheckSkip, "ingest is off")
}
