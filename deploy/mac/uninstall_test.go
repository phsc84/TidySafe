package mac

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/pcsetup"
)

// runRemove runs script after the functions of uninstall.sh, in dir.
func runRemove(t *testing.T, dir, script string) (string, error) {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		if runtime.GOOS == "darwin" {
			t.Fatal("no bash on the Mac")
		}
		t.Skip("no bash on this PC; runs on the Mac")
	}
	cmd := exec.Command(bash, "-c", "set -u\n"+blockOf(t, uninstallSh, "fn")+"\n"+script+"\n")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return strings.ReplaceAll(string(out), "\r\n", "\n"), err
}

// tree writes files with their name as content; a name that ends with / is a folder.
func tree(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, n := range names {
		p := filepath.Join(dir, filepath.FromSlash(n))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(n, "/") {
			os.MkdirAll(p, 0o755)
		} else if err := os.WriteFile(p, []byte(n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func files(dir string) (out []string) {
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			r, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(r))
		}
		return nil
	})
	return out
}

// Documents that are not filed go into a folder beside the archive, all of them and unchanged (I2).
func TestKeepDocs(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "inbox/a b.pdf", "inbox/.DS_Store", "review/2026/-c.pdf", "review/.trash/d.pdf", "review/.trash/Ü $x.pdf", "duplicates/.DS_Store", "duplicates/x/", "TidySafe – not filed/old.pdf")
	out, err := runRemove(t, dir, `doc_count inbox review duplicates none
to=$(free_name "TidySafe – not filed"); keep_docs "$to" inbox review duplicates none || exit 1
doc_count inbox review duplicates; for d in inbox review duplicates; do drop_empty "$d" || exit 2; done`)
	if err != nil || out != "4\n0\n" {
		t.Fatalf("%q %v", out, err)
	}
	want := []string{"TidySafe – not filed 2/bin/d.pdf", "TidySafe – not filed 2/bin/Ü $x.pdf", "TidySafe – not filed 2/inbox/.DS_Store", "TidySafe – not filed 2/inbox/a b.pdf",
		"TidySafe – not filed 2/review/2026/-c.pdf", "TidySafe – not filed/old.pdf"}
	got := files(dir)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("files\n got %q\nwant %q", got, want)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "TidySafe – not filed 2", "inbox", "a b.pdf")); string(b) != "inbox/a b.pdf" {
		t.Errorf("content %q", b)
	}
	// What is there already is never overwritten.
	if _, err := runRemove(t, dir, `keep_docs "TidySafe – not filed"`); err == nil {
		t.Error("an existing folder was used")
	}
}

// A folder with a document in it is never removed.
func TestDropEmpty(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "a/_ingested/2026-12/", "a/.DS_Store", "a/.tidysafe-group-test", "b/x/doc.pdf", "b/.DS_Store")
	if out, err := runRemove(t, dir, `drop_empty a && drop_empty none && [ ! -e a ] && ! drop_empty b`); err != nil {
		t.Errorf("%q %v", out, err)
	}
	if got := files(dir); !slices.Equal(got, []string{"b/.DS_Store", "b/x/doc.pdf"}) {
		t.Errorf("left %q", got)
	}
}

func TestDropKeyLine(t *testing.T) {
	dir := t.TempDir()
	a, b := opts+" ssh-ed25519 AAAA tidysafe-pc@PC1\n", opts+" ssh-ed25519 BBBB tidysafe-pc@PC10\n"
	os.WriteFile(filepath.Join(dir, "keys"), []byte(a+b+"# note\n"), 0o644)
	out, err := runRemove(t, dir, `key_names keys | join; echo; drop_key_line keys PC1 && drop_key_line none PC1; key_names keys; key_names none`)
	if got, _ := os.ReadFile(filepath.Join(dir, "keys")); err != nil || out != "PC1, PC10\nPC10\n" || string(got) != b+"# note\n" {
		t.Errorf("%q %v, file %q", out, err, got)
	}
}

// Every entry of the group goes, inherited or not; those of others stay (macOS only: ACLs).
func TestStripACL(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("needs the ACLs of macOS; runs on the Mac")
	}
	dir := t.TempDir()
	out, err := runRemove(t, dir, `mkdir p && chmod +a "group:staff allow list,search,readattr,file_inherit,directory_inherit" p || exit 1
mkdir "p/sub dir" && echo x >"p/sub dir/a b.txt" && echo x >"p/-n" || exit 1
ln -s "sub dir" p/link
chmod +a "group:admin allow read" "p/sub dir/a b.txt" && chmod +a "group:staff deny delete" "p/sub dir/a b.txt" || exit 1
[ "$(acl_count staff p)" -ge 5 ] || { ls -leR p; exit 2; }
strip_acl staff "$PWD/p" || exit 3
acl_count staff p; acl_count admin p; cat "p/sub dir/a b.txt"`)
	if err != nil || out != "0\n1\nx\n" {
		t.Errorf("%q %v", out, err)
	}
}

// The script and the window know the same steps, events and questions; the lines for the app are made as in
// the installer; and nothing is deleted with a path that comes from the settings.
func TestUninstallScript(t *testing.T) {
	src := strings.ReplaceAll(uninstallSh, "\r\n", "\n")
	mark := regexp.MustCompile(`(?s)\nmark\(\) \{.*?\n\}\n`)
	if m := mark.FindString(src); m == "" || m != mark.FindString(strings.ReplaceAll(installSh, "\r\n", "\n")) {
		t.Error("mark differs from the installer's")
	}
	var got, want []string
	for _, m := range regexp.MustCompile(`(?m)^\s*step ([a-z]+) "([^"]+)"$`).FindAllStringSubmatch(src, -1) {
		got = append(got, m[1]+"|"+m[2])
	}
	for _, s := range slices.Concat(pcsetup.RevokeSteps, pcsetup.UninstallSteps) {
		want = append(want, s.ID+"|"+s.Title)
	}
	if !slices.Equal(got, want) {
		t.Errorf("steps\n got %q\nwant %q", got, want)
	}
	if m := regexp.MustCompile(`(?m)\bask ([a-z]+) '`).FindAllStringSubmatch(src, -1); len(m) != 1 || m[0][1] != "confirm" {
		t.Errorf("questions %q", m)
	}
	allowed := []string{"/Users/tidysafe-tunnel", "/Users/tidysafe", "/usr/local/etc/tidysafe", "/usr/local/var/tidysafe", "/usr/local/var/tidysafe-llm", "/usr/local/var/tidysafe-signing",
		`"$AHOME/tidysafe-test"`, `"$AHOME/.tidysafe-model"`, `"$SRC"`}
	n := 0
	for _, m := range regexp.MustCompile(`rm -rf ([^;\n]+)`).FindAllStringSubmatch(src, -1) {
		for _, p := range strings.Fields(m[1]) {
			if n++; !slices.Contains(allowed, p) {
				t.Errorf("rm -rf %s", p)
			}
		}
	}
	if n != len(allowed) {
		t.Errorf("%d folders are deleted, want %d", n, len(allowed))
	}
	if strings.Index(src, "step documents") > strings.Index(src, "rm -rf") {
		t.Error("something is deleted before the documents are kept")
	}
}
