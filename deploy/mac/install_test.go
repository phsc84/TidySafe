package mac

import (
	"crypto/sha256"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/configs"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/pcsetup"
)

//go:embed install.sh
var installSh string

//go:embed uninstall.sh
var uninstallSh string

//go:embed golive-check.sh
var goliveSh string

const opts = `restrict,port-forwarding,permitopen="127.0.0.1:8484",command="/usr/bin/false"`

// block cuts the function between "# --- NAME begin" and "# --- NAME end ---" out of the installer.
func block(t *testing.T, name string) string { t.Helper(); return blockOf(t, installSh, name) }

func blockOf(t *testing.T, src, name string) string {
	t.Helper()
	s := strings.ReplaceAll(src, "\r\n", "\n")
	begin := strings.Index(s, "# --- "+name+" begin")
	end := strings.Index(s, "# --- "+name+" end ---")
	if begin < 0 || end < begin {
		t.Fatalf("%s markers missing in the script", name)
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

// drop_retired takes out what the program no longer knows (C150, C230), however it is written, and nothing else.
func TestDropRetired(t *testing.T) {
	sh, fn := shell(t), block(t, "retired")
	with := func(section, lines string) string {
		s := strings.ReplaceAll(string(configs.PolicyExample), "\r\n", "\n")
		i := strings.Index(s, "\n"+section+":")
		if i < 0 {
			t.Fatalf("no section %s", section)
		}
		i += 1 + strings.Index(s[i+1:], "\n") + 1
		return s[:i] + lines + s[i:]
	}
	for _, c := range []struct{ name, section, lines, kept, said string }{
		{"nothing", "ui", "", "", ""},
		{"uploads", "ingest", "  scan_interval: 30s\n  # mine\n  stable_after: 60s   # old\n", "  # mine\n", "ingest.scan_interval\ningest.stable_after\n"},
		{"inline", "ui", "  username: anna\n  api: { enabled: true, rate_limit_per_hour: 60 }   # old\n", "", "ui.username\nui.api\n"},
		{"block", "ui", "  api:\n    enabled: true\n    # note\n    rate_limit_per_hour: 60\n  # mine\n  ssh_host: mac\n", "    # note\n  # mine\n", "ui.api\nui.ssh_host\n"},
	} {
		file := filepath.Join(t.TempDir(), "policy.yaml")

		const tail = "\n# end\n"
		if err := os.WriteFile(file, []byte(with(c.section, c.lines)+tail), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(sh, "-c", fn+"\ndrop_retired \"$FS_FILE\"\n")
		cmd.Env = append(os.Environ(), "FS_FILE="+filepath.ToSlash(file))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v: %s", c.name, err, out)
		}
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		got := strings.ReplaceAll(string(b), "\r\n", "\n")
		if said := strings.ReplaceAll(string(out), "\r\n", "\n"); got != with(c.section, c.kept)+tail || said != c.said {
			t.Errorf("%s: said %q, file\n%s", c.name, said, got)
		}
		if _, err := config.Parse([]byte(got)); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		if _, err := config.Parse([]byte(with(c.section, c.lines))); (err != nil) != (c.said != "") {
			t.Errorf("%s: before: %v", c.name, err)
		}
	}
}

// The scripts read policy.yaml only through the program (C136): reading YAML with sed and awk got valid
// files wrong. Every key they ask for is a setting.
func TestSettingsReadByProgram(t *testing.T) {
	p, err := config.ParseLoose(configs.PolicyExample)
	if err != nil {
		t.Fatal(err)
	}
	key := regexp.MustCompile(`(?:\$\(|<\(|\b)(?:val|names|expect) "?([a-z_]+\.[a-z_.]*[a-z_]|accounts|clients|[a-z]+_[a-z_]+)\b`)
	for name, src := range map[string]string{"install.sh": installSh, "uninstall.sh": uninstallSh, "golive-check.sh": goliveSh} {
		n := 0
		for _, m := range key.FindAllStringSubmatch(src, -1) {
			k := m[1]
			if strings.HasSuffix(k, "paths.tools") {
				k += ".git"
			}
			if _, err := p.Value(k); err != nil {
				t.Errorf("%s: %q: %v", name, m[0], err)
			}
			n++
		}
		if n < 3 {
			t.Errorf("%s: only %d settings found", name, n)
		}
		for _, line := range strings.Split(src, "\n") {
			if (strings.Contains(line, "sed -n") || strings.Contains(line, "awk '")) && (strings.Contains(line, "policy.yaml") || strings.Contains(line, "$POLICY")) {
				t.Errorf("%s reads the settings itself: %s", name, line)
			}
		}
	}
}

// TestScriptsParse: the Mac scripts are valid bash (bash -n), so a typo cannot stop them half-way
// on the Mac.
func TestScriptsParse(t *testing.T) {
	bash := findBash(t)
	for name, src := range map[string]string{"install.sh": installSh, "uninstall.sh": uninstallSh, "golive-check.sh": goliveSh} {
		cmd := exec.Command(bash, "-n")
		cmd.Stdin = strings.NewReader(strings.ReplaceAll(src, "\r\n", "\n"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s: %v: %s", name, err, out)
		}
	}
}

// runLLM runs script after the installer's functions for the model server.
func runLLM(t *testing.T, script string, env ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(shell(t), "-c", block(t, "llm")+"\n"+script+"\n")
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	return strings.ReplaceAll(string(out), "\r\n", "\n"), err
}

// The model's files are found, the server's version compared and the digest read as the installer needs it (App. K).
func TestLLMHelpers(t *testing.T) {
	const tags = `{"models":[{"name":"other:1b","digest":"` + "1111111111111111111111111111111111111111111111111111111111111111" + `","details":{"format":"gguf"}},` +
		`{"name":"some:12b","model":"some:12b","digest":"2222222222222222222222222222222222222222222222222222222222222222","details":{"family":""}},` +
		`{"name":"plain:latest","digest":"sha256:3333333333333333333333333333333333333333333333333333333333333333","details":{}}]}`
	for _, c := range []struct{ script, want string }{
		{`manifests_of gemma4:12b`, "manifests-v2/ollama.com/library/gemma4/12b\nmanifests/registry.ollama.ai/library/gemma4/12b\n"},
		{`manifests_of plain`, "manifests-v2/ollama.com/library/plain/latest\nmanifests/registry.ollama.ai/library/plain/latest\n"},
		{`manifests_of someone/model:4b`, "manifests-v2/ollama.com/someone/model/4b\nmanifests/registry.ollama.ai/someone/model/4b\n"},
		{`manifests_of example.org/someone/model:4b`, "manifests-v2/example.org/someone/model/4b\nmanifests/example.org/someone/model/4b\n"},
		{`printf %s "$TAGS" | digest_from some:12b`, strings.Repeat("2", 64) + "\n"},
		{`printf %s "$TAGS" | digest_from plain`, strings.Repeat("3", 64) + "\n"},
		{`printf %s "$TAGS" | digest_from missing:1b`, ""},
		{`version_ok 0.40.21 0.40.21 && version_ok 0.40.100 0.40.21 && version_ok 1.0.0 0.40.21 && echo yes`, "yes\n"},
		{`version_ok 0.40.3 0.40.21 || version_ok "" 0.40.21 || echo no`, "no\n"},
	} {
		if got, _ := runLLM(t, c.script, "TAGS="+tags); got != c.want {
			t.Errorf("%s = %q, want %q", c.script, got, c.want)
		}
	}
}

// The top folder of an external disk goes to the admin user, and only if it is not theirs yet (C200).
func TestOwnDiskTop(t *testing.T) {
	sh := shell(t)
	fn := block(t, "disk-top")
	for _, c := range []struct{ name, owner, want string }{
		{"root", "0", "chown admin:staff /Volumes/My Disk\n"},
		{"no real owner", "99", "chown admin:staff /Volumes/My Disk\n"},
		{"already right", "501", ""},
	} {
		// stat and chown are replaced: the test may not change an owner, and stat differs on the PC.
		script := "ADMIN=admin; ADMIN_UID=501\nstat() { echo " + c.owner + "; }\nchown() { echo \"chown $*\"; }\n" +
			fn + "\nown_disk_top '/Volumes/My Disk'\n"
		cmd := exec.Command(sh)
		cmd.Stdin = strings.NewReader(script)
		out, err := cmd.CombinedOutput()
		if err != nil || string(out) != c.want {
			t.Errorf("%s: %q, %v, want %q", c.name, out, err, c.want)
		}
	}
	if !strings.Contains(installSh, "\n  own_disk_top \"$DISK\"") {
		t.Error("the installer does not call own_disk_top")
	}
}

// set_digest pins the model (C119) without touching a pin the user keeps on purpose.
func TestSetDigest(t *testing.T) {
	file := func(model, digest string) string {
		return "classification:\n  llm:\n    model: " + model + "\n    model_digest: \"" + digest + "\"   # optional\n    timeout: 60s\n"
	}
	for _, c := range []struct{ name, before, oldModel, oldDigest, model, digest, want string }{
		{"empty", file("m:1", ""), "", "", "m:1", "", file("m:1", "new")},
		{"pinned, same model", file("m:1", "pin"), "m:1", "pin", "m:1", "pin", file("m:1", "pin")},
		{"another model, its old pin", file("m:2", "pin"), "m:1", "pin", "m:2", "pin", file("m:2", "new")},
		{"another model with a pin of its own", file("m:2", "mine"), "m:1", "pin", "m:2", "mine", file("m:2", "mine")},
		{"indented by more", strings.ReplaceAll(file("m:1", ""), "    ", "        "), "", "", "m:1", "", strings.ReplaceAll(file("m:1", "new"), "    ", "        ")},
	} {
		p := filepath.Join(t.TempDir(), "policy.yaml")
		if err := os.WriteFile(p, []byte(c.before), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := runLLM(t, `set_digest "$F" new "$OM" "$OD" "$M" "$D"`, "F="+filepath.ToSlash(p), "OM="+c.oldModel, "OD="+c.oldDigest,
			"M="+c.model, "D="+c.digest); err != nil {
			t.Fatalf("%s: %v: %s", c.name, err, out)
		}
		if b, _ := os.ReadFile(p); strings.ReplaceAll(string(b), "\r\n", "\n") != c.want {
			t.Errorf("%s:\n%s\nwant\n%s", c.name, b, c.want)
		}
	}
}

// copy_model copies one model, checks every file against its name and leaves other models behind. A
// damaged file stops it before the manifest is written, so the copy does not count as a model.
func TestCopyModel(t *testing.T) {
	if err := exec.Command(shell(t), "-c", "command -v shasum").Run(); err != nil { // as the script finds it
		if runtime.GOOS == "darwin" {
			t.Fatal("no shasum on the Mac")
		}
		t.Skip("no shasum on this PC; runs on the Mac")
	}
	from, to := t.TempDir(), t.TempDir()
	put := func(name, content string) {
		t.Helper()
		p := filepath.Join(from, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	blob := func(content string) string {
		h := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
		put("blobs/sha256-"+h, content)
		return h
	}
	a, b, other := blob("weights a"), blob("weights b"), blob("another model")
	const manifest = "manifests/registry.ollama.ai/library/m/1b"
	put(manifest, `{"config":{"digest":"sha256:`+a+`"},"layers":[{"digest":"sha256:`+b+`"},{"digest":"sha256:`+a+`"}]}`)
	cp := func(model string) (string, error) {
		return runLLM(t, `copy_model "$FROM" "$TO" "$M"`, "FROM="+filepath.ToSlash(from), "TO="+filepath.ToSlash(to), "M="+model)
	}
	there := func(name string) bool {
		_, err := os.Stat(filepath.Join(to, filepath.FromSlash(name)))
		return err == nil
	}
	put("blobs/sha256-"+b, "damaged")
	if out, err := cp("m:1b"); err == nil || !strings.Contains(out, "damaged file of the model: "+b) || there(manifest) || there("blobs/sha256-"+b) {
		t.Fatalf("damaged file: %v %q, manifest %v", err, out, there(manifest))
	}
	put("blobs/sha256-"+b, "weights b")
	if out, err := cp("m:1b"); err != nil || !there(manifest) || !there("blobs/sha256-"+a) || !there("blobs/sha256-"+b) {
		t.Fatalf("copy: %v %q", err, out)
	}
	if there("blobs/sha256-"+other) || there("blobs/.new") || there(".files") {
		t.Error("more than the model was copied, or a work file was left")
	}
	// The second index of newer versions: a link to a list that is itself a blob, and may be the only index.
	has := func(want bool, args string) {
		t.Helper()
		if _, err := runLLM(t, "has_model "+args, "FROM="+filepath.ToSlash(from), "TO="+filepath.ToSlash(to)); (err == nil) != want {
			t.Errorf("has_model %s: %v, want %v", args, err == nil, want)
		}
	}
	c := blob("weights c")
	variant := blob(`{"schemaVersion":2,"layers":[{"digest":"sha256:` + c + `"}]}`)
	// one variant was downloaded, the other never
	list := blob(`{"manifests":[{"digest":"sha256:` + variant + `"},{"digest":"sha256:` + strings.Repeat("0", 64) + `"}]}`)
	const v2 = "manifests-v2/ollama.com/library/m/1b"
	put("manifests-v2/ollama.com/library/m/x", "")
	link := func(tag string) {
		t.Helper()
		if err := os.Symlink("../../../../blobs/sha256-"+list, filepath.Join(from, "manifests-v2", "ollama.com", "library", "m", tag)); err != nil {
			if runtime.GOOS == "darwin" {
				t.Fatal(err)
			}
			t.Skip("no symlinks on this PC; runs on the Mac")
		}
	}
	has(true, `"$TO" m:1b "$FROM"`)
	link("1b")
	link("2b")
	has(false, `"$TO" m:1b "$FROM"`) // the copy lacks an index that the source has
	has(true, `"$TO" m:1b`)
	for _, m := range []string{"m:1b", "m:2b"} {
		if out, err := cp(m); err != nil {
			t.Fatalf("copy %s: %v %q", m, err, out)
		}
		has(true, `"$TO" `+m+` "$FROM"`)
	}
	if !there(v2) || !there("blobs/sha256-"+list) || !there("blobs/sha256-"+c) {
		t.Error("the second index or its files were not copied")
	}
	if fi, err := os.Lstat(filepath.Join(to, filepath.FromSlash(v2))); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the second index is no link any more: %v", err)
	}
	if _, err := cp("missing:1b"); err == nil {
		t.Error("a missing model was copied")
	}
}

// runApp runs script after the installer's functions for the PC app.
func runApp(t *testing.T, stdin, script string) (string, error) {
	t.Helper()
	bash := findBash(t)
	cmd := exec.Command(bash, "-c", "set -eu\nAPP=\"\"; BEGUN=no; ENDED=no\n"+block(t, "app")+"\n"+script+"\n")
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.Output()
	return strings.ReplaceAll(string(out), "\r\n", "\n"), err
}

// The lines for the PC app (SPEC-pc §20.3.2, C136): only with a nonce, one line each, no control
// characters, and no document text can imitate one.
func TestAppLines(t *testing.T) {
	const at = "@00112233445566778899aabbccddeeff\t"
	const app = "APP=00112233445566778899aabbccddeeff\n"
	for _, c := range []struct {
		name, stdin, script, want string
		fails                     bool
	}{
		{"step and ok", "", app + `step prepare "Prepare the Mac"; ok "7 folders"; info "3.1 GB"; warn 'a "b" $c %s \n'`,
			"\n" + at + "step\tprepare\n\n" + at + "ok\t7 folders\n\n" + at + "info\t3.1 GB\n\n" + at + `warn` + "\t" + `a "b" $c %s \n` + "\n", false},
		{"control characters", "", app + `ok "$(printf 'a\tb\nc\033[1md\177')"`, "\n" + at + "ok\ta b c [1md \n", false},
		{"umlauts", "", app + `plan new "Mode: dry run → supervised, Prämie"`, "\n" + at + "plan\tnew\tMode: dry run → supervised, Prämie\n", false},
		{"answer", "p\\a s$s \n", app + `ask settings "never shown"; printf '[%s]' "$ANSWER"`, "\n" + at + `ask` + "\tsettings\n" + `[p\a s$s ]`, false},
		{"connection ends", "", app + `ask confirm x; echo no`, "\n" + at + "ask\tconfirm\n\n" + at + "stop\tno\tThe connection ended before the answer.\n", true},
		{"stop after the begin", "", app + `BEGUN=yes; die "a reason"; echo no`, "\n" + at + "stop\tyes\ta reason\n", true},
		{"error in a function", "", app + "trap 'ended $?' EXIT; f() { false; echo no; }; f; echo no", "\n" + at + "stop\tno\tAn unexpected error; the details show the last command. No document was changed; the installation can be run again.\n", true},
		{"one reason only", "", app + "trap 'ended $?' EXIT; f() { die why; }; f", "\n" + at + "stop\tno\twhy\n", true},
		{"end without error", "", app + "trap 'ended $?' EXIT; ok fine", "\n" + at + "ok\tfine\n", false},
		{"by hand", "yes\n", `step prepare "Prepare"; ok fine; plan new thing; plan same other; ask confirm 'Sure? '; echo "$ANSWER"`,
			"\n== Prepare\n  ok: fine\n  - thing\n    (as it is) other\nSure? yes\n", false},
	} {
		got, err := runApp(t, c.stdin, c.script)
		if (err != nil) != c.fails {
			t.Errorf("%s: %v", c.name, err)
		}
		if got != c.want {
			t.Errorf("%s:\n%q\nwant\n%q", c.name, got, c.want)
		}

	}
}

// Questions go only through ask, so the app always knows when the script waits; the steps are the ones
// the window knows (pcsetup.InstallSteps), in their order.
func TestAppSteps(t *testing.T) {
	src := strings.ReplaceAll(installSh, "\r\n", "\n")
	rest := strings.Replace(src, block(t, "app"), "", 1)
	if strings.Contains(rest, "read -r -p") || strings.Contains(rest, "read -p") {
		t.Error("a question outside ask")
	}
	var got []string
	for _, m := range regexp.MustCompile(`(?m)^\s*step ([a-z]+) "([^"]+)"$`).FindAllStringSubmatch(rest, -1) {
		got = append(got, m[1]+"|"+m[2])
	}
	var want []string
	for _, s := range pcsetup.InstallSteps {
		want = append(want, s.ID+"|"+s.Title)
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("steps of the script:\n%s\nof the window:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, m := range regexp.MustCompile(`\bask ([a-z-]+) `).FindAllStringSubmatch(rest, -1) {
		if !map[string]bool{"confirm": true, "disk-access": true, "settings": true}[m[1]] {
			t.Errorf("the window does not know the question %s", m[1])
		}
	}
}

// The name of a PC on the Mac (SPEC §6.5): from its request, else from the comment of its key; always one
// that `secrets set pc-token` takes.
func TestPCName(t *testing.T) {
	sh := shell(t)
	const key = "ssh-ed25519 AAAA tidysafe-pc@OLD-PC\n"
	for _, c := range [][3]string{{"DESK_1\n", key, "DESK_1"}, {"", key, "OLD-PC"}, {"", "", "PC"}, {"a b;$(x)\nsecond\n", key, "a-b---x-"}, {strings.Repeat("x", 40), key, strings.Repeat("x", 32)}} {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "pc-wants-token"), []byte(c[0]), 0o600)
		if c[1] != "" {
			os.WriteFile(filepath.Join(dir, "pc-tunnel.pub"), []byte(c[1]), 0o600)
		}
		cmd := exec.Command(sh, "-c", "set -eu\n"+block(t, "pc")+"\npc_name\n")
		cmd.Dir = dir
		if out, err := cmd.Output(); err != nil || string(out) != c[2] {
			t.Errorf("%q: %q %v, want %q", c[0], out, err, c[2])
		}
	}
}

// findBash: the bash of the Mac; on the PC the one of Git, which check.ps1 needs anyway, also when only git
// is in the PATH.
func findBash(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		if git, err := exec.LookPath("git"); err == nil {
			for dir := filepath.Dir(git); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
				if bash := filepath.Join(dir, "bin", "bash.exe"); isFile(bash) {
					return bash
				}
			}
		}
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatal("no bash")
	}
	return bash
}

func isFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}
