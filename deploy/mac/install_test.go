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

const opts = `restrict,port-forwarding,permitopen="127.0.0.1:8484",command="/usr/bin/false"`

// put_key_line keeps one line per PC in authorized_keys (SPEC §20.2 step 4, C87). The function is
// cut out of the installer between its markers and run with sh, so the test needs no source tree.
func TestPutKeyLine(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		if runtime.GOOS == "darwin" {
			t.Fatal("no sh on the Mac")
		}
		t.Skip("no sh on this PC; runs on the Mac")
	}
	s := strings.ReplaceAll(installSh, "\r\n", "\n")
	begin := strings.Index(s, "# --- key-line begin")
	end := strings.Index(s, "# --- key-line end ---")
	if begin < 0 || end < begin {
		t.Fatal("key-line markers missing in install.sh")
	}
	fn := s[begin:end]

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
