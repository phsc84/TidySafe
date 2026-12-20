package mac

import (
	_ "embed"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

//go:embed install.sh
var installSh string

//go:embed uninstall.sh
var uninstallSh string

//go:embed golive-check.sh
var goliveSh string

const opts = `restrict,port-forwarding,permitopen="127.0.0.1:8484",command="/usr/bin/false"`

// block cuts the function between "# --- NAME begin" and "# --- NAME end ---" out of the installer.
func block(t *testing.T, name string) string {
	t.Helper()
	s := strings.ReplaceAll(installSh, "\r\n", "\n")
	begin := strings.Index(s, "# --- "+name+" begin")
	end := strings.Index(s, "# --- "+name+" end ---")
	if begin < 0 || end < begin {
		t.Fatalf("%s markers missing in install.sh", name)
	}
	return s[begin:end]
}

// shell finds sh: on the Mac it must be there, on the PC the test skips without it.
func shell(t *testing.T) string {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		if runtime.GOOS == "darwin" {
			t.Fatal("no sh on the Mac")
		}
		t.Skip("no sh on this PC; runs on the Mac")
	}
	return sh
}

// put_key_line keeps one line per PC in authorized_keys (SPEC §20.2 step 4, C87). The function is
// cut out of the installer between its markers and run with sh, so the test needs no source tree.
func TestPutKeyLine(t *testing.T) {
	sh := shell(t)
	fn := block(t, "key-line")

	dir := t.TempDir()
	keys := filepath.Join(dir, "authorized_keys")
	put := func(key string) {
		t.Helper()
		// Arguments through the environment: Windows would mangle the quotes in argv for Git Bash.
		cmd := exec.Command(sh, "-c", fn+"\nput_key_line \"$PKL_FILE\" \"$PKL_OPTS\" \"$PKL_KEY\"\n")
		cmd.Env = append(os.Environ(), "PKL_FILE="+filepath.ToSlash(keys), "PKL_OPTS="+opts, "PKL_KEY="+key)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("put_key_line: %v: %s", err, out)
		}
	}
	read := func() []string {
		t.Helper()
		b, err := os.ReadFile(keys)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimSuffix(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n"), "\n")
	}
	if err := os.WriteFile(keys, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	const (
		a1    = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIA1 tidysafe-pc@PC-A"
		a2    = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIA2 tidysafe-pc@PC-A"
		b1    = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIB1 tidysafe-pc@PC-B"
		plain = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIC1"
	)
	put(a1)
	put(b1)
	put(a1) // the same key again: still one line
	if got := read(); len(got) != 2 || got[0] != opts+" "+b1 || got[1] != opts+" "+a1 {
		t.Fatalf("after a1, b1, a1: %q", got)
	}
	put(a2) // PC-A with a new key replaces its old line, PC-B stays
	if got := read(); len(got) != 2 || got[0] != opts+" "+b1 || got[1] != opts+" "+a2 {
		t.Fatalf("after the new key of PC-A: %q", got)
	}
	put(plain) // a key without comment replaces nothing else
	put(plain)
	if got := read(); len(got) != 3 || got[2] != opts+" "+plain {
		t.Fatalf("after a key without comment: %q", got)
	}
}

// fill_settings enters what the Mac knows where policy.yaml still holds the example (C96), and
// never changes a value somebody entered.
func TestFillSettings(t *testing.T) {
	sh := shell(t)
	fn := block(t, "fill")
	const (
		example = "paths:\n  archive_root_id: \"00000000-0000-4000-8000-000000000000\"   # marker\ncontrol:\n  allowed_uids: [501]\ningest:\n  source: \"/Users/ADMIN/Library/Mobile Documents/com~apple~CloudDocs/tidysafe-upload\"\n"
		id      = "6F1C2B3A-1111-4222-8333-944445555666"
	)
	run := func(src, uid string) (string, string) {
		t.Helper()
		file := filepath.Join(t.TempDir(), "policy.yaml")
		if err := os.WriteFile(file, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(sh, "-c", fn+"\nfill_settings \"$FS_FILE\" \"$FS_UID\" \"$FS_HOME\" \"$FS_ID\"\n")
		cmd.Env = append(os.Environ(), "FS_FILE="+filepath.ToSlash(file), "FS_UID="+uid, "FS_HOME=/Users/anna", "FS_ID="+id)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("fill_settings: %v: %s", err, out)
		}
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(b), "\r\n", "\n"), string(out)
	}
	got, said := run(example, "502")
	for _, want := range []string{`archive_root_id: "` + id + `"   # marker`, "allowed_uids: [502]", `source: "/Users/anna/Library/Mobile Documents/`} {
		if !strings.Contains(got, want) {
			t.Errorf("filled file lacks %q:\n%s", want, got)
		}
	}
	for _, want := range []string{"filled in: allowed_uids", "filled in: archive_root_id", "filled in: ingest.source"} {
		if !strings.Contains(said, want) {
			t.Errorf("output lacks %q: %q", want, said)
		}
	}
	got, said = run(example, "501") // uid 501 is the example's value: nothing to change there
	if !strings.Contains(got, "allowed_uids: [501]") || strings.Contains(said, "allowed_uids") {
		t.Errorf("uid 501: %q, said %q", got, said)
	}
	entered := strings.NewReplacer("00000000-0000-4000-8000-000000000000", "AAAAAAAA-0000-4000-8000-000000000001",
		"[501]", "[501, 503]", "/Users/ADMIN/", "/Users/bob/").Replace(example)
	if got, said = run(entered, "502"); got != entered || said != "" {
		t.Errorf("entered values changed:\n%s\nsaid %q", got, said)
	}
}

// TestScriptsParse: the Mac scripts are valid bash (bash -n), so a typo cannot stop them half-way
// on the Mac.
func TestScriptsParse(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		if runtime.GOOS == "darwin" {
			t.Fatal("no bash on the Mac")
		}
		t.Skip("no bash on this PC; runs on the Mac")
	}
	for name, src := range map[string]string{"install.sh": installSh, "uninstall.sh": uninstallSh, "golive-check.sh": goliveSh} {
		cmd := exec.Command(bash, "-n")
		cmd.Stdin = strings.NewReader(strings.ReplaceAll(src, "\r\n", "\n"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s: %v: %s", name, err, out)
		}
	}
}
