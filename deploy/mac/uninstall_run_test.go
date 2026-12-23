//go:build !darwin

package mac

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// This run is never built for a Mac, which may have a real TidySafe.

// The commands of macOS as far as uninstall.sh needs them, for a run in a folder of the test.
const standIns = `
export SUDO_USER=anna; PATH="$R/none:$PATH"
id() { if [ "${2:-}" = "" ]; then echo 0; else echo 501; fi; }
sudo() { while [ $# -gt 0 ]; do case "$1" in -u) shift 2 ;; -H) shift ;; *) break ;; esac; done; "$@"; }
dscl() {
  case "$2 ${4:-}" in "-read NFSHomeDirectory") echo "NFSHomeDirectory: $R/Users/anna"; return ;; esac
  p="$R/ds${3#"$R"}"
  case "$2" in -read) [ -e "$p" ] ;; -delete) [ -n "${STUCK:-}" ] || rm -f "$p" ;; esac
}
launchctl() { echo "launchctl $*" >>"$R/log"; [ "$1" = bootstrap ]; }
stat() { echo 1; }
find() { a=(); for x in "$@"; do case "$x" in -x|-acl) ;; *) a+=("$x") ;; esac; done; command find "${a[@]}"; }
strip_acl() { echo "strip $*" >>"$R/log"; }
acl_count() { echo 0; }
install() { cp "$5" "$6"; }
df() { printf 'x\nx 1 1 1 1 /\n'; }
pmset() { echo ' sleep 0'; }
chown() { :; }; chflags() { :; }; dseditgroup() { :; }; dscacheutil() { :; }; pkill() { :; }; security() { :; }; pfctl() { :; }
`

// The whole script in a folder of the test: what goes, what stays, and that a second run continues.
func TestUninstallRun(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash on this PC")
	}
	const kit = "Users/anna/tidysafe-install/"
	installed := []string{kit + "policy.yaml", kit + "anchors.log", "usr/local/etc/tidysafe/policy.yaml", "usr/local/bin/tidysafe", "usr/local/var/tidysafe/sock", "usr/local/var/tidysafe-llm/models/m",
		"usr/local/var/tidysafe-signing/k", "Users/tidysafe/state/audit/2026-12.jsonl", "Users/tidysafe/rules/rules.yaml", "Users/tidysafe-tunnel/.ssh/x", "etc/pf.anchors/tidysafe",
		"etc/ssh/sshd_config.d/tidysafe.conf", "Library/LaunchDaemons/local.tidysafe.daemon.plist", "Library/LaunchDaemons/local.tidysafe.pf.plist", "Library/LaunchDaemons/local.tidysafe.llm.plist",
		"Users/anna/Library/LaunchAgents/local.tidysafe.ingest.plist", "Users/anna/Library/Logs/tidysafe-ingest.err", "Users/anna/tidysafe-test/x",
		"ds/Users/tidysafe", "ds/Groups/tidysafe", "ds/Users/tidysafe-llm", "ds/Groups/tidysafe-llm", "ds/Users/tidysafe-tunnel", "ds/Groups/tidysafe-tunnel", "data/Archive/.tidysafe-probe/p"}
	others := []string{"Library/LaunchDaemons/other.plist", "Users/anna/mine.txt", "etc/other", "usr/local/bin/other", "data/Archive/Bank/a.pdf"}
	for _, c := range []struct {
		name, args, answer, env string
		docs                    []string // in TidySafe's folders and the upload folder
		stays                   []string // beside the others
		want                    []string // in the output
		fails                   bool
	}{
		{name: "no", args: "--scope all", answer: "no", stays: installed, want: []string{"Nothing was removed"}, fails: true},
		{name: "nothing to keep", args: "--scope all", answer: "yes", want: []string{"done\tall\tyes", "deleted for good", "todo\tAt the Mac's screen"}},
		{name: "documents and history", args: "--scope all --pc PC1 --history yes", answer: "yes",
			docs: []string{"data/tidysafe/inbox/a b.pdf", "data/tidysafe/review/.trash/c.pdf", "Users/anna/cloud/up/_ingested/2026-12/d.pdf"},
			stays: []string{"data/TidySafe – not filed/inbox/a b.pdf", "data/TidySafe – not filed/bin/c.pdf", "Users/anna/cloud/up/_ingested/2026-12/d.pdf",
				"Users/anna/TidySafe history D/journal/2026-12.jsonl", "Users/anna/TidySafe history D/rules.yaml", "Users/anna/TidySafe history D/policy.yaml", "Users/anna/TidySafe history D/anchors.log"},
			want: []string{"done\tall\tyes", "still has 1 files", "kept\tThe history", "installed on these PCs: PC2."}},
		{name: "a user cannot be deleted", args: "--scope all", answer: "yes", env: "STUCK=1", stays: append(slices.Clone(installed[:2]), installed[18:24]...),
			want: []string{"done\tall\tno", "warn\tThe hidden user or group tidysafe "}},
		{name: "archive away, documents there", args: "--scope all", answer: "no", env: "AWAY=1", docs: []string{"data/tidysafe/review/a.pdf"},
			stays: append(slices.Clone(installed), "data/tidysafe/review/a.pdf"), want: []string{"stop\tno\tThe disk with the archive is not connected"}, fails: true},
		{name: "one PC", args: "--scope pc --pc PC1", stays: installed, want: []string{"done\tpc\tyes"}},
		{name: "no name", args: "--scope pc --pc a;b", stays: installed, want: []string{"needs --pc NAME"}, fails: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			tree(t, root, slices.Concat(installed, others, c.docs)...)
			tree(t, root, "none/", "data/tidysafe/inbox/", "data/tidysafe/review/", "data/tidysafe/duplicates/", "data/tidysafe/.DS_Store", "Users/anna/cloud/up/")
			keys := filepath.Join(root, "Users", "tidysafe-tunnel", ".ssh", "authorized_keys")
			os.WriteFile(keys, []byte("x tidysafe-pc@PC1\nx tidysafe-pc@PC2\n"), 0o644)
			os.WriteFile(filepath.Join(root, "data", "Archive", ".tidysafe-root"), []byte("ABC\n"), 0o644)
			tool := "#!/bin/bash\ncase \"$1 $5\" in 'policy paths.archive_root') echo \"$R/data/Archive${AWAY:+-away}\" ;; 'policy paths.archive_root_id') echo abc ;; 'policy ingest.source') echo \"$R/Users/anna/cloud/up\" ;;" +
				" policy*) echo \"$R/data/tidysafe/${5#paths.}\" ;; secrets*) echo \"$*\" >>\"$R/log\"; echo '2026-12-01  PC1' ;; esac\n"
			tree(t, root, kit+"bin/")
			for _, f := range []string{kit + "bin/tidysafe", "usr/local/bin/tidysafe"} {
				os.WriteFile(filepath.Join(root, filepath.FromSlash(f)), []byte(tool), 0o755)
			}
			// Every path of the system points into the folder of the test, and the stand-ins come after the functions.
			src := regexp.MustCompile(`(^|[\s"'=(|])/(Users|usr/local|Library|etc|opt)/`).ReplaceAllString(strings.ReplaceAll(uninstallSh, "\r\n", "\n"), `$1$$R/$2/`)
			if regexp.MustCompile(`rm -rf /`).MatchString(src) {
				t.Fatal("a path of the system is left in the script")
			}
			src = strings.Replace(src, "# --- fn end ---\n", standIns, 1)
			src = strings.ReplaceAll(src, `"/Users/$TU"`, `"$R/Users/$TU"`)
			script := filepath.Join(root, filepath.FromSlash(kit), "uninstall.sh")
			os.WriteFile(script, []byte(src), 0o755)
			cmd := exec.Command(bash, "-c", `export R="$(cd "$ROOT" && pwd)"; bash "$R/`+kit+`uninstall.sh" `+strings.ReplaceAll(c.args, ";", `\;`)+` --app 00112233445566778899aabbccddeeff`)
			cmd.Env = append(os.Environ(), "ROOT="+filepath.ToSlash(root), "MSYS=winsymlinks:nativestrict", c.env)
			cmd.Stdin = strings.NewReader(c.answer + "\n")
			b, err := cmd.CombinedOutput()
			out := string(b)
			if (err != nil) != c.fails {
				t.Errorf("%s: %v", c.name, err)
			}
			for _, w := range append(c.want, "hello\t1") {
				if !strings.Contains(out, w) && !(c.name == "no name" && w == "hello\t1") {
					t.Errorf("%s: %q is missing in\n%s", c.name, w, out)
				}
			}
			if strings.Contains(out, "command not found") || strings.Contains(out, "unbound variable") {
				t.Errorf("%s:\n%s", c.name, out)
			}
			var got []string
			date := regexp.MustCompile(`history \d{4}-\d\d-\d\d`)
			for _, f := range files(root) {
				if f != "log" && !strings.HasSuffix(f, "/uninstall.sh") && !strings.HasSuffix(f, "bin/tidysafe") && !strings.HasSuffix(f, "authorized_keys") && !strings.HasSuffix(f, ".DS_Store") && !strings.HasSuffix(f, ".tidysafe-root") {
					got = append(got, date.ReplaceAllString(f, "history D"))
				}
			}
			want := slices.DeleteFunc(slices.Concat(c.stays, others), func(f string) bool { return strings.HasSuffix(f, "bin/tidysafe") })
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("%s: files\n got %q\nwant %q\n%s", c.name, got, want, out)
			}
			if _, err := os.Stat(filepath.Join(root, "data", "Archive", ".tidysafe-root")); (err == nil) != (c.answer != "yes") {
				t.Errorf("%s: the marker of the archive: %v", c.name, err)
			}
			if c.name == "one PC" {
				log, _ := os.ReadFile(filepath.Join(root, "log"))
				if k, _ := os.ReadFile(keys); string(k) != "x tidysafe-pc@PC2\n" || !strings.Contains(string(log), "secrets remove pc-token PC1") {
					t.Errorf("keys %q, log %q", k, log)
				}
			}
		})
	}
}
