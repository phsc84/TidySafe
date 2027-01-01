package pipeline

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/phsc84/tidysafe/internal/config"
)

// Doctor-only checks S14 and S15 (§6.7, §25 question 3, decided in M4.7, C71): they read files
// and ask the daemon, and run no program. `sshd -T` needs root and `launchctl print` would need
// os/exec outside extract and rulesrepo (§5.1); the installer keeps its `sshd -T` check (§20.2).

// Paths of the Mac SSH setup (§20.2, App. H), relative to DoctorEnv.Root.
const (
	TunnelUser         = "tidysafe-tunnel"
	sshdMainConfig     = "etc/ssh/sshd_config"
	sshdIncludeDir     = "etc/ssh/sshd_config.d"
	sshdTidySafeConfig = "etc/ssh/sshd_config.d/tidysafe.conf"
	tunnelKeys         = "Users/" + TunnelUser + "/.ssh/authorized_keys"
	// IngestAgentLabel is the LaunchAgent of the upload agent (App. F).
	IngestAgentLabel = "local.tidysafe.ingest"
)

// rootOwner is the uid that must own the SSH files (root; tests use their own uid).
var rootOwner uint32

// DoctorEnv is what S14 and S15 need.
type DoctorEnv struct {
	Policy *config.Policy
	// Root is "/" on the Mac; tests pass a temp folder.
	Root string
	// Home is the home folder of the user running doctor (S15 runs for the admin user).
	Home string
	// Ingest is the agent state from the daemon's status answer; nil if the daemon did not answer.
	Ingest *IngestStatus
	// DaemonUp: the daemon answered status.
	DaemonUp bool
	// UID is the user running doctor, named when a file cannot be read for lack of permission (C88).
	UID int
}

// DoctorOnlyChecks runs S14 and S15. Both are warnings: they never stop the daemon (§6.7).
func DoctorOnlyChecks(env DoctorEnv) []CheckResult {
	root := env.Root
	if root == "" {
		root = "/"
	}
	run := func(id, title string, fn func() (string, error)) CheckResult {
		r := CheckResult{ID: id, Title: title, Status: CheckOK, OnFail: OnWarning}
		detail, err := fn()
		switch {
		case errors.Is(err, errSkip):
			r.Status, r.Detail = CheckSkip, detail
		case err != nil:
			r.Status, r.Detail = CheckWarn, err.Error()
		default:
			r.Detail = detail
		}
		return r
	}
	return []CheckResult{
		run("S14", "SSH restrictions for "+TunnelUser, func() (string, error) { return checkTunnel(root, env.Policy) }),
		run("S15", "ingest: upload folder, inbox access, upload agent", func() (string, error) { return checkIngest(env) }),
	}
}

// tunnelKeyPrefix is the restriction prefix of every authorized_keys line (App. H).
func tunnelKeyPrefix(port string) string {
	return `restrict,port-forwarding,permitopen="127.0.0.1:` + port + `",command="/usr/bin/false" `
}

// tunnelDirectives are the settings of App. H that make the tunnel user forward-only (I15), as
// lower-case keyword → value. ClientAliveInterval only has to be set (§20.4.3).
func tunnelDirectives(port string) map[string]string {
	return map[string]string{
		"authenticationmethods":        "publickey",
		"passwordauthentication":       "no",
		"kbdinteractiveauthentication": "no",
		"allowtcpforwarding":           "local",
		"permitopen":                   "127.0.0.1:" + port,
		"permitlisten":                 "none",
		"gatewayports":                 "no",
		"x11forwarding":                "no",
		"allowagentforwarding":         "no",
		"allowstreamlocalforwarding":   "no",
		"permittunnel":                 "no",
		"permittty":                    "no",
		"permituserrc":                 "no",
		"forcecommand":                 "/usr/bin/false",
	}
}

func checkTunnel(root string, p *config.Policy) (string, error) {
	_, port, err := net.SplitHostPort(p.UI.Bind)
	if err != nil {
		return "", fmt.Errorf("ui.bind %q", p.UI.Bind)
	}
	keysPath := filepath.Join(root, filepath.FromSlash(tunnelKeys))
	if _, err := os.Lstat(keysPath); errors.Is(err, fs.ErrNotExist) {
		return "no PC paired yet (the installer sets up " + TunnelUser + " when the PC app hands over its key, §20.2)", errSkip
	}
	keys, err := readRootFile(keysPath)
	if err != nil {
		return "", err
	}
	prefix := tunnelKeyPrefix(port)
	n := 0
	for i, line := range strings.Split(string(keys), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.HasPrefix(line, prefix+"ssh-ed25519 ") {
			return "", fmt.Errorf("%s line %d does not start with the restriction prefix of App. H", keysPath, i+1)
		}
		n++
	}
	if n == 0 {
		return "", fmt.Errorf("%s has no key; run the PC app's setup", keysPath)
	}

	conf, err := readRootFile(filepath.Join(root, filepath.FromSlash(sshdTidySafeConfig)))
	if err != nil {
		return "", err
	}
	if err := checkMatchBlock(conf, port); err != nil {
		return "", fmt.Errorf("%s: %w", sshdTidySafeConfig, err)
	}
	main, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(sshdMainConfig)))
	if err != nil {
		return "", err
	}
	if !includesDropIns(main) {
		return "", fmt.Errorf("/%s has no Include line for /%s/* (§20.2 step 3)", sshdMainConfig, sshdIncludeDir)
	}
	// sshd applies the first value it reads; another drop-in with a Match block could come first.
	others, _ := filepath.Glob(filepath.Join(root, filepath.FromSlash(sshdIncludeDir), "*"))
	for _, o := range others {
		if filepath.Base(o) == "tidysafe.conf" {
			continue
		}
		b, err := os.ReadFile(o)
		if err != nil {
			return "", fmt.Errorf("it is not known whether another file overrides App. H (%w); check with: sudo sshd -T -C user=%s,host=pc,addr=127.0.0.1", err, TunnelUser)
		}
		if hasMatch(b) {
			return "", fmt.Errorf("%s has a Match block, which could override App. H; check with: sudo sshd -T -C user=%s,host=pc,addr=127.0.0.1", o, TunnelUser)
		}
	}
	return fmt.Sprintf("%d PC key(s), forward to 127.0.0.1:%s only", n, port), nil
}

// readRootFile reads a regular file that belongs to root and that no one else may change (§20.2).
func readRootFile(path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if fi.Mode().Perm()&0o022 != 0 {
		return nil, fmt.Errorf("%s is writable by group or others (mode %04o)", path, fi.Mode().Perm())
	}
	if uid, ok := ownerUID(fi); ok && uid != rootOwner {
		return nil, fmt.Errorf("%s belongs to uid %d, not root", path, uid)
	}
	return os.ReadFile(path)
}

// sshdLines returns the keyword and value of each setting line (lower-case keyword).
func sshdLines(b []byte) [][2]string {
	var out [][2]string
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, _ := strings.Cut(strings.Join(strings.Fields(line), " "), " ")
		if before, after, ok := strings.Cut(k, "="); ok { // "Key=value"
			k, v = before, strings.TrimSpace(after+" "+v)
		}
		out = append(out, [2]string{strings.ToLower(k), strings.TrimSpace(v)})
	}
	return out
}

func checkMatchBlock(b []byte, port string) error {
	want := tunnelDirectives(port)
	got := map[string]string{}
	in := false
	for _, kv := range sshdLines(b) {
		if kv[0] == "match" {
			in = strings.EqualFold(kv[1], "User "+TunnelUser)
			continue
		}
		if in {
			if _, seen := got[kv[0]]; !seen { // sshd applies the first value
				got[kv[0]] = kv[1]
			}
		}
	}
	if len(got) == 0 {
		return fmt.Errorf("no Match User %s block", TunnelUser)
	}
	for k, v := range want {
		if !strings.EqualFold(got[k], v) {
			return fmt.Errorf("%s is %q, App. H wants %q", k, got[k], v)
		}
	}
	if n, err := strconv.Atoi(got["clientaliveinterval"]); err != nil || n <= 0 {
		return errors.New("ClientAliveInterval is not set (App. H)")
	}
	return nil
}

func includesDropIns(b []byte) bool {
	for _, kv := range sshdLines(b) {
		if kv[0] == "include" {
			for _, f := range strings.Fields(kv[1]) {
				if f == "/"+sshdIncludeDir+"/*" || f == "/"+sshdIncludeDir+"/*.conf" {
					return true
				}
			}
		}
	}
	return false
}

func hasMatch(b []byte) bool {
	for _, kv := range sshdLines(b) {
		if kv[0] == "match" {
			return true
		}
	}
	return false
}

func checkIngest(env DoctorEnv) (string, error) {
	in := env.Policy.Ingest
	if !in.Enabled {
		return "ingest is off", errSkip
	}
	home := filepath.Clean(env.Home)
	if env.Home == "" || !strings.HasPrefix(filepath.Clean(in.Source), home+string(filepath.Separator)) {
		return "run as the admin user, whose home holds ingest.source: tidysafe doctor", errSkip
	}
	plist := filepath.Join(home, "Library", "LaunchAgents", IngestAgentLabel+".plist")
	fi, err := os.Lstat(plist)
	if errors.Is(err, fs.ErrPermission) {
		// The admin user's ~/Library is private: run as the daemon user, the file cannot be seen,
		// which is not the same as missing (C88).
		return fmt.Sprintf("not checked as uid %d: run doctor as the admin user", env.UID), errSkip
	}
	if err != nil || !fi.Mode().IsRegular() {
		return "", fmt.Errorf("%s is missing; run the installer (docs/GUIDE-install.md, B2)", plist)
	}
	if err := readableDir(in.Source); err != nil {
		return "", fmt.Errorf("ingest.source is not readable (iCloud Drive access, §22.4.4): %w", err)
	}
	done := filepath.Join(in.Source, in.DoneSubdir)
	target := done
	if _, err := os.Lstat(done); errors.Is(err, fs.ErrNotExist) {
		target = in.Source // created at the first upload
	}
	if err := writable(target); err != nil {
		return "", fmt.Errorf("%s/ cannot be created or written: %w", in.DoneSubdir, err)
	}
	if err := writable(env.Policy.Paths.Inbox); err != nil {
		return "", fmt.Errorf("inbox is not writable for the agent (group tidysafe, §22.4.4): %w", err)
	}
	switch {
	case !env.DaemonUp:
		return "files ok; the daemon did not answer, so the agent's heartbeat was not checked", nil
	case env.Ingest == nil:
		return "", errors.New("the daemon reports ingest as off; reload the policy")
	case !env.Ingest.Running:
		return "", fmt.Errorf("the upload agent has not reported to the daemon; check: launchctl print gui/$(id -u)/%s", IngestAgentLabel)
	case !env.Ingest.SourceOK:
		return "", errors.New("the upload agent cannot read ingest.source")
	case env.Ingest.Blocked:
		return "", errors.New("the upload agent does not reach the inbox, or works with other folders than the daemon; restart the daemon after a change of the folders")
	}
	return "agent running", nil
}
