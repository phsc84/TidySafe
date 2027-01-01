package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/configs"
)

func example() string { return string(configs.PolicyExample) }

func TestExamplePolicyLoads(t *testing.T) {
	l, err := Parse(configs.PolicyExample)
	if err != nil {
		t.Fatalf("example policy: %v", err)
	}
	p := l.Policy
	if len(l.Warnings) != 0 {
		t.Errorf("warnings: %v", l.Warnings)
	}
	if len(l.SHA256) != 64 {
		t.Errorf("sha256 = %q", l.SHA256)
	}
	if p.Runtime.Mode != ModeDryRun || p.Runtime.ScanInterval.D() != 10*time.Second {
		t.Errorf("runtime = %+v", p.Runtime)
	}
	if got := strings.Join(p.CategoriesByPrecedence(), ","); got != "steuern,versicherung,kreditauszug,kontoauszug,rechnung" {
		t.Errorf("categories by precedence = %s", got)
	}
	if p.Secrets.File != "/Users/tidysafe/state/secrets.yaml" {
		t.Errorf("secrets.file = %q", p.Secrets.File)
	}
	if len(p.IgnoreRE) != 3 || len(p.ArchiveSync.IgnoreRE) != 5 || p.Location == nil {
		t.Errorf("derived values missing: %d %d %v", len(p.IgnoreRE), len(p.ArchiveSync.IgnoreRE), p.Location)
	}
	if !p.IgnoreRE[1].MatchString("scan.crdownload") || p.IgnoreRE[0].MatchString("scan.pdf") {
		t.Error("ignore patterns do not behave as in App. C")
	}
	if p.Ingest.StaleAfter.D() != 15*time.Minute || p.Classification.LLM.AutoFile.MinPriorApprovals != 3 {
		t.Error("nested values not decoded")
	}
}

// TestDefaultsApply removes optional keys from the example and expects the §7.1 defaults.
func TestDefaultsApply(t *testing.T) {
	src := example()
	for _, line := range []string{
		"  scan_interval: 10s               # looks for new files, in the upload folder and the inbox\n",
		"\n    num_ctx: 8192\n",
		"  bind: 127.0.0.1:8484             # loopback only; the PC app comes through its SSH tunnel (§20)\n",
		"  ocr: { enabled: true, languages: [deu, eng], max_pages: 10, dpi: 300 }\n",
		"secrets:\n  file: /Users/tidysafe/state/secrets.yaml\n",
	} {
		if !strings.Contains(src, line) {
			t.Fatalf("example no longer contains %q", line)
		}
		repl := ""
		if strings.HasPrefix(line, "\n") {
			repl = "\n"
		}
		src = strings.Replace(src, line, repl, 1)
	}
	l, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	p := l.Policy
	if p.Runtime.ScanInterval.D() != 10*time.Second || p.Classification.LLM.NumCtx != 8192 || p.UI.Bind != "127.0.0.1:8484" {
		t.Errorf("defaults not applied: %+v %d %q", p.Runtime.ScanInterval, p.Classification.LLM.NumCtx, p.UI.Bind)
	}
	if p.Extraction.OCR.DPI != 300 || strings.Join(p.Extraction.OCR.Languages, ",") != "deu,eng" {
		t.Errorf("ocr defaults: %+v", p.Extraction.OCR)
	}
	if p.Secrets.File != "/Users/tidysafe/state/secrets.yaml" {
		t.Errorf("secrets.file default = %q", p.Secrets.File)
	}
}

func TestPartialNestedKeepsDefaults(t *testing.T) {
	src := strings.Replace(example(), "  ocr: { enabled: true, languages: [deu, eng], max_pages: 10, dpi: 300 }", "  ocr: { dpi: 200 }", 1)
	l, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if o := l.Policy.Extraction.OCR; o.DPI != 200 || o.MaxPages != 10 || !o.Enabled {
		t.Errorf("ocr = %+v", o)
	}
}

func TestUnknownModeMeansDryRun(t *testing.T) {
	for _, mode := range []string{"yolo", `""`, "LIVE"} {
		src := strings.Replace(example(), "  mode: dry_run ", "  mode: "+mode+" ", 1)
		l, err := Parse([]byte(src))
		if err != nil {
			t.Fatalf("mode %s: %v", mode, err)
		}
		if l.Policy.Runtime.Mode != ModeDryRun || len(l.Warnings) != 1 {
			t.Errorf("mode %s -> %q, warnings %v (I8)", mode, l.Policy.Runtime.Mode, l.Warnings)
		}
	}
	src := strings.Replace(example(), "  mode: dry_run ", "  mode: live ", 1)
	if l, err := Parse([]byte(src)); err != nil || l.Policy.Runtime.Mode != ModeLive {
		t.Errorf("live: %v", err)
	}
}

// TestConstraints breaks one value of the example per case; the error must name the key.
func TestConstraints(t *testing.T) {
	tests := []struct {
		name, old, new, key string
	}{
		{"unknown key", "  scan_interval: 10s", "  scan_interval: 10s\n  scan_intervall: 60s", "scan_intervall"},
		{"unknown top-level key", "version: 3", "version: 3\nextra: 1", "extra"},
		{"duplicate key", "  scan_interval: 10s", "  scan_interval: 10s\n  scan_interval: 30s", "scan_interval"},
		{"version", "version: 3", "version: 2", "version"},
		{"duration as number", "  scan_interval: 10s", "  scan_interval: 60", "duration must be a string"},
		{"duration garbage", "  scan_interval: 10s", "  scan_interval: soon", "soon"},
		{"scan_interval low", "  scan_interval: 10s", "  scan_interval: 5s", "runtime.scan_interval"},
		{"scan_interval high", "  scan_interval: 10s", "  scan_interval: 11m", "runtime.scan_interval"},
		{"stable_after low", "  stable_after: 20s", "  stable_after: 9s", "runtime.stable_after"},
		{"stable_after high", "  stable_after: 20s", "  stable_after: 31m", "runtime.stable_after"},
		{"max_files_per_run", "  max_files_per_run: 50", "  max_files_per_run: 0", "runtime.max_files_per_run"},
		{"max_file_size_mb", "  max_file_size_mb: 100", "  max_file_size_mb: 501", "runtime.max_file_size_mb"},
		{"max_moves_per_hour", "  max_moves_per_hour: 60", "  max_moves_per_hour: 1001", "runtime.max_moves_per_hour"},
		{"circuit breaker", "consecutive_errors: 5", "consecutive_errors: 51", "consecutive_errors"},
		{"kill switch relative", "kill_switch_file: /usr/local/etc/tidysafe/STOP", "kill_switch_file: STOP", "runtime.kill_switch_file"},
		{"kill switch in root", "kill_switch_file: /usr/local/etc/tidysafe/STOP", "kill_switch_file: /Volumes/Data/tidysafe/inbox/STOP", "must not be inside paths.inbox"},
		{"min free disk", "  min_free_disk_mb: 2048", "  min_free_disk_mb: 99", "runtime.min_free_disk_mb"},
		{"path relative", "  inbox: /Volumes/Data/tidysafe/inbox", "  inbox: Data/inbox", "paths.inbox"},
		{"path not canonical", "  inbox: /Volumes/Data/tidysafe/inbox", "  inbox: /Volumes/Data/tidysafe/../tidysafe/inbox", "not canonical"},
		{"path trailing slash", "  review: /Volumes/Data/tidysafe/review", "  review: /Volumes/Data/tidysafe/review/", "not canonical"},
		{"path root", "  review: /Volumes/Data/tidysafe/review", "  review: /", "not canonical"},
		{"path NFD", "  review: /Volumes/Data/tidysafe/review", "  review: /Volumes/Data/tidysafe/Ru\u0308ckfrage", "NFC"},
		{"path missing", "  duplicates: /Volumes/Data/tidysafe/duplicates\n", "", "paths.duplicates: is required"},
		{"roots overlap", "  review: /Volumes/Data/tidysafe/review", "  review: /Volumes/Data/tidysafe/inbox/review", "overlaps"},
		{"roots equal", "  duplicates: /Volumes/Data/tidysafe/duplicates", "  duplicates: /Volumes/Data/tidysafe/review", "overlaps"},
		{"archive root id", `archive_root_id: "00000000-0000-4000-8000-000000000000"`, `archive_root_id: "not-a-uuid"`, "paths.archive_root_id"},
		{"archive folder path", "archive_folders: []", "archive_folders: [Bank/Konto]", "paths.archive_folders"},
		{"category outside the archive folders", "archive_folders: []", "archive_folders: [Steuern]", "categories.rechnung.dir"},
		{"payment kind", "payments: {}", "payments: {Hausbank: cash}", "payments.Hausbank"},
		{"payment name", "payments: {}", "payments: {Haus_bank: bank}", "payments"},
		{"payment template without methods", `  document:  "{date}_{issuer}_{label}"`, `  document:  "{sender}_{date}_{payment}"`, "{payment} needs"},
		{"old folder", "old_folders: []", `old_folders: ["a/b"]`, "archive_sync.old_folders"},
		{"separate by", `    dir: "Steuern/{year}"`, "    dir: \"Steuern/{year}\"\n    separate_by: person", "categories.steuern.separate_by"},
		{"separate by client without clients", `    dir: "Steuern/{year}"`, "    dir: \"Steuern/{year}\"\n    separate_by: client", "needs your client numbers"},
		{"client number", "clients: {}", `clients: {"12a45": Anna}`, "clients"},
		{"client number short", "clients: {}", `clients: {"12.34": Anna}`, "clients"},
		{"client number twice", "clients: {}", `clients: {"123.456": Anna, "123456": Bruno}`, "listed twice"},
		{"client label", "clients: {}", `clients: {"123.456": ""}`, "clients.123.456"},
		{"contract number", "contracts: {}", `contracts: {"K/100200": Anna}`, "contracts"},
		{"contract number short", "contracts: {}", `contracts: {"ABC-1234": Anna}`, "at least 5 digits"},
		{"contract number long", "contracts: {}", `contracts: {"1234567890123456789012345678901": Anna}`, "at most 30"},
		{"contract number twice", "contracts: {}", `contracts: {"k-100.200": Anna, "K 100200": Bruno}`, "listed twice"},
		{"contract label", "contracts: {}", `contracts: {"K-100200": " "}`, "contracts.K-100200"},
		{"tool relative", "    git:       /usr/bin/git", "    git:       git", "paths.tools.git"},
		{"tool missing", "    sips:      /usr/bin/sips\n", "", "paths.tools.sips: is required"},
		{"uids empty", "  allowed_uids: [501]", "  allowed_uids: []", "control.allowed_uids"},
		{"uid root", "  allowed_uids: [501]", "  allowed_uids: [501, 0]", "control.allowed_uids"},
		{"file type unknown", "file_types: [pdf, jpeg, png, tiff, heic]", "file_types: [pdf, exe]", "file_types"},
		{"file type twice", "file_types: [pdf, jpeg, png, tiff, heic]", "file_types: [pdf, pdf]", "listed twice"},
		{"file types empty", "file_types: [pdf, jpeg, png, tiff, heic]", "file_types: []", "file_types"},
		{"ignore pattern", `ignore_patterns: ['^\.', '\.(part|tmp|crdownload)$', '^~\$']`, `ignore_patterns: ['(?<=x)']`, "ignore_patterns"},
		{"extraction timeout", "  timeout: 60s\n  pdf_text_min_chars", "  timeout: 1s\n  pdf_text_min_chars", "extraction.timeout"},
		{"ocr pages", "max_pages: 10", "max_pages: 51", "extraction.ocr.max_pages"},
		{"ocr dpi", "dpi: 300", "dpi: 100", "extraction.ocr.dpi"},
		{"ocr language", "languages: [deu, eng]", "languages: [deu, \"eng; rm\"]", "extraction.ocr.languages"},
		{"ocr languages empty", "languages: [deu, eng]", "languages: []", "extraction.ocr.languages"},
		{"text head", "  text_head_chars: 2000", "  text_head_chars: 100", "extraction.text_head_chars"},
		{"account iban", `"LI7899999000000123456": Privat`, `"LI78": Privat`, "accounts"},
		{"account label", `"LI7899999000000123456": Privat`, `"LI7899999000000123456": "Privat/Konto"`, "accounts.LI7899999000000123456"},
		{"category id", "  steuern:\n", "  Steuern:\n", "categories.Steuern"},
		{"category dir absolute", `    dir: "Steuern/{year}"`, `    dir: "/Steuern/{year}"`, "categories.steuern.dir"},
		{"category dir dotdot", `    dir: "Steuern/{year}"`, `    dir: "Steuern/../x"`, "categories.steuern.dir"},
		{"category dir placeholder", `    dir: "Steuern/{year}"`, `    dir: "Steuern/{issuer}"`, "unknown placeholder {issuer}"},
		{"category dir braces", `    dir: "Steuern/{year}"`, `    dir: "Steuern/{year"`, "unbalanced braces"},
		{"category template", "    template: statement\n    label: Kreditauszug", "    template: letter\n    label: Kreditauszug", "categories.kreditauszug.template"},
		{"category label", "    label: Steuerdokument", "    label: Steuer dokument", "categories.steuern.label"},
		{"category description long", `    description: "Bank account statements"`, `    description: "` + strings.Repeat("x", 301) + `"`, "at most 300"},
		{"category description missing", "    description: \"Bank account statements\"\n", "", "categories.kontoauszug.description: is required"},
		{"precedence range", "    precedence: 90", "    precedence: 1000", "categories.rechnung.precedence"},
		{"precedence unique", "    precedence: 90", "    precedence: 40", "must be unique"},
		{"signal term long", "signal_terms: [Police,", "signal_terms: [" + strings.Repeat("p", 61) + ",", "signal_terms"},
		{"signal terms many", "signal_terms: [Police,", "signal_terms: [" + strings.Repeat("a,", 30) + "Police,", "at most 30"},
		{"name template placeholder", `  document:  "{date}_{issuer}_{label}"`, `  document:  "{date}_{issuer}_{amount}"`, "unknown placeholder {amount}"},
		{"name template slash", `  document:  "{date}_{issuer}_{label}"`, `  document:  "{date}/../{issuer}"`, "must not contain a slash"},
		{"name template dot", `  document:  "{date}_{issuer}_{label}"`, `  document:  ".{date}_{issuer}"`, "must not start with a dot"},
		{"min issuer chars", "min_issuer_chars: 5", "min_issuer_chars: 2", "min_issuer_chars"},
		{"lookback", "ambiguity_lookback_days: 760", "ambiguity_lookback_days: 30", "ambiguity_lookback_days"},
		{"llm provider", "    provider: ollama ", "    provider: openai ", "classification.llm.provider"},
		{"llm endpoint remote", "    endpoint: http://127.0.0.1:11434", "    endpoint: http://10.10.10.10:11434", "classification.llm.endpoint"},
		{"llm model missing", `    model: "gemma4:12b"`, `    model: ""`, "classification.llm.model"},
		{"llm max tokens", "    max_tokens: 512", "    max_tokens: 32", "classification.llm.max_tokens"},
		{"llm num ctx", "    num_ctx: 8192", "    num_ctx: 1024", "classification.llm.num_ctx"},
		{"llm timeout", "    timeout: 120s", "    timeout: 11m", "classification.llm.timeout"},
		{"llm max input", "    max_input_chars: 6000", "    max_input_chars: 100", "classification.llm.max_input_chars"},
		{"auto file confidence", "min_confidence: 0.85", "min_confidence: 1.5", "min_confidence"},
		{"auto file approvals", "min_prior_approvals: 3", "min_prior_approvals: 0", "min_prior_approvals"},
		{"auto file category", "categories: [], min_prior", "categories: [unknown], min_prior", "auto_file.categories"},
		{"ui bind localhost", "  bind: 127.0.0.1:8484", "  bind: localhost:8484", "host must be 127.0.0.1"},
		{"ui bind all", "  bind: 127.0.0.1:8484", "  bind: 0.0.0.0:8484", "host must be 127.0.0.1"},
		{"ui bind ipv6", "  bind: 127.0.0.1:8484", "  bind: \"[::1]:8484\"", "host must be 127.0.0.1"},
		{"ui bind port", "  bind: 127.0.0.1:8484", "  bind: 127.0.0.1:99999", "ui.bind"},
		{"ui bind no port", "  bind: 127.0.0.1:8484", "  bind: 127.0.0.1", "ui.bind"},
		{"timezone", "  timezone: Europe/Zurich", "  timezone: Mars/Olympus", "ui.timezone"},
		{"timezone local", "  timezone: Europe/Zurich", "  timezone: Local", "ui.timezone"},
		{"max rows", "max_rows: 500", "max_rows: 10", "ui.since.max_rows"},
		{"refresh", "refresh_seconds: 60", "refresh_seconds: 5", "ui.since.refresh_seconds"},
		{"attention zero", "  review_older_than: 168h", "  review_older_than: 0s", "attention.review_older_than"},
		{"sync interval", "  interval: 15m", "  interval: 30s", "archive_sync.interval"},
		{"sync ratio", "  max_missing_ratio: 0.2", "  max_missing_ratio: 0", "archive_sync.max_missing_ratio"},
		{"sync pattern", `'^\._']`, `'^\._', '[']`, "archive_sync.ignore_patterns"},
		{"ingest source outside iCloud", `  source: "/Users/ADMIN/Library/Mobile Documents/com~apple~CloudDocs/tidysafe-upload"`, `  source: "/Users/ADMIN/Downloads"`, "ingest.source"},
		{"ingest source in root", `  source: "/Users/ADMIN/Library/Mobile Documents/com~apple~CloudDocs/tidysafe-upload"`, `  source: "/Volumes/Data/tidysafe/inbox/x"`, "ingest.source"},
		{"ingest done subdir", "  done_subdir: _ingested", "  done_subdir: a/b", "ingest.done_subdir"},
		{"scan interval of its own for uploads (C230)", "  done_subdir: _ingested", "  done_subdir: _ingested\n  scan_interval: 10s", "scan_interval"},
		{"ingest max files", "  max_files_per_scan: 50", "  max_files_per_scan: 0", "ingest.max_files_per_scan"},
		{"ingest stale", "  stale_after: 15m", "  stale_after: 5m", "ingest.stale_after"},
		{"secrets relative", "  file: /Users/tidysafe/state/secrets.yaml", "  file: secrets.yaml", "secrets.file"},
		{"second document", "version: 3", "version: 3\n---\nversion: 3", "single YAML document"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			src := example()
			if !strings.Contains(src, tc.old) {
				t.Fatalf("example does not contain %q", tc.old)
			}
			src = strings.Replace(src, tc.old, tc.new, 1)
			_, err := Parse([]byte(src))
			if err == nil {
				t.Fatalf("expected an error mentioning %q", tc.key)
			}
			if !errors.Is(err, ErrInvalid) {
				t.Errorf("error does not wrap ErrInvalid: %v", err)
			}
			if !strings.Contains(err.Error(), tc.key) {
				t.Errorf("error does not mention %q:\n%v", tc.key, err)
			}
		})
	}
}

func TestIngestDisabledNeedsNoSource(t *testing.T) {
	src := strings.Replace(example(), "  enabled: true\n  source:", "  enabled: false\n  source:", 1)
	src = strings.Replace(src, `  source: "/Users/ADMIN/Library/Mobile Documents/com~apple~CloudDocs/tidysafe-upload"`, `  source: ""`, 1)
	if _, err := Parse([]byte(src)); err != nil {
		t.Fatal(err)
	}
}

func TestReportsAllProblems(t *testing.T) {
	src := strings.Replace(example(), "version: 3", "version: 1", 1)
	src = strings.Replace(src, "  bind: 127.0.0.1:8484", "  bind: 0.0.0.0:8484", 1)
	_, err := Parse([]byte(src))
	var ve *ValidationError
	if !errors.As(err, &ve) || len(ve.Problems) != 2 {
		t.Fatalf("want 2 problems, got %v", err)
	}
}

func TestEmptyAndLoad(t *testing.T) {
	if _, err := Parse(nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty: %v", err)
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing.yaml")); err == nil || errors.Is(err, ErrInvalid) {
		t.Errorf("missing file: %v", err)
	}
	path := filepath.Join(t.TempDir(), "policy.yaml")
	if err := os.WriteFile(path, configs.PolicyExample, 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := Parse(configs.PolicyExample); again.SHA256 != l.SHA256 {
		t.Error("policy_sha256 differs between Load and Parse")
	}
}

func TestFingerprint(t *testing.T) {
	in := FingerprintInput{
		PolicySHA256: strings.Repeat("a", 64), RulesSHA256: strings.Repeat("b", 64),
		Provider: "ollama", Model: "gemma4:12b", ModelDigest: "c7597fc9", PromptSHA256: strings.Repeat("c", 64),
		TidysafeVersion: "v0.1.0",
	}
	a, err := Fingerprint(in)
	if err != nil || len(a) != 64 {
		t.Fatalf("fingerprint %q, %v", a, err)
	}
	if b, _ := Fingerprint(in); a != b {
		t.Error("not deterministic")
	}
	// Every input changes the fingerprint (§8.5).
	for name, mut := range map[string]func(*FingerprintInput){
		"policy": func(f *FingerprintInput) { f.PolicySHA256 = strings.Repeat("d", 64) },
		"rules":  func(f *FingerprintInput) { f.RulesSHA256 = "" },
		"prov":   func(f *FingerprintInput) { f.Provider = "openai_compat" },
		"model":  func(f *FingerprintInput) { f.Model = "qwen3.5:9b" },
		"digest": func(f *FingerprintInput) { f.ModelDigest = "x" },
		"prompt": func(f *FingerprintInput) { f.PromptSHA256 = "" },
		"ver":    func(f *FingerprintInput) { f.TidysafeVersion = "v0.1.1" },
	} {
		c := in
		mut(&c)
		if b, _ := Fingerprint(c); b == a {
			t.Errorf("%s does not change the fingerprint", name)
		}
	}
	// Pinned value: the encoding of §8.5 must not change silently (it keys the dry-run memo).
	// Computed independently as sha256 of the JCS text
	// {"model":"gemma4:12b","model_digest":"c7597fc9","policy_sha256":"aa…","prompt_sha256":"cc…",
	//  "provider":"ollama","rules_sha256":"bb…","tidysafe_version":"v0.1.0"}.
	const want = "c9fa0ce891bb8e0df2a738c1420e3d49c775d2d6a23160812d80c0e7b00e4b5c"
	if a != want {
		t.Errorf("fingerprint = %s, want %s", a, want)
	}
}

func TestInArchive(t *testing.T) {
	all, some := Paths{}, Paths{ArchiveFolders: []string{"11_Vers&Schadenfälle", "Bank"}}
	for dir, want := range map[string]bool{"Bank": true, "bank/{year}": true, "Bank/x/y": true, "11_Vers&Schadenfälle/2026": true,
		"Bank2": false, "Privat/Bank": false, "": false, "{year}/Bank": false} {
		if some.InArchive(dir) != want {
			t.Errorf("%q: want %v", dir, want)
		}
		if !all.InArchive(dir) {
			t.Errorf("%q: without archive_folders the whole archive counts", dir)
		}
	}
}

func TestLiveDir(t *testing.T) {
	p := &Policy{}
	if got := p.LiveDir("Bank/_old/2024"); got != "Bank/_old/2024" {
		t.Errorf("without old_folders: %q", got)
	}
	p.ArchiveSync.OldFolders = []string{"_old"}
	for in, want := range map[string]string{"Bank/_old/2024": "Bank/2024", "Bank/_OLD": "Bank", "Bank/x_old/2024": "Bank/x_old/2024", "Bank": "Bank"} {
		if got := p.LiveDir(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// An upload waits 20 to 30 seconds in the upload folder (C228); the same settings count for the inbox (C230).
func TestIngestDefaults(t *testing.T) {
	if in := Default().Runtime; in.ScanInterval.D() != 10*time.Second || in.StableAfter.D() != 20*time.Second {
		t.Errorf("%+v", in)
	}
}
