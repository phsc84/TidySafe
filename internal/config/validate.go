package config

import (
	"fmt"
	"net"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/llm"
	"github.com/phsc84/tidysafe/internal/naming"
)

var (
	categoryIDRE   = regexp.MustCompile(`^[a-z][a-z0-9_]{1,31}$`)
	uuidRE         = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	ocrLanguageRE  = regexp.MustCompile(`^[a-z]{3}(_[a-z]+)?$`) // tesseract codes: deu, eng, chi_sim
	contractRE     = regexp.MustCompile(`^[A-Za-z0-9]+([.\- ][A-Za-z0-9]+)*$`)
	digitRE        = regexp.MustCompile(`[0-9]`)
	clientNumberRE = regexp.MustCompile(`^[0-9]+([.\- ][0-9]+)*$`)
	placeholderRE  = regexp.MustCompile(`\{[^{}]*\}`)
	iCloudSourceRE = regexp.MustCompile(`^/Users/[^/]+/Library/Mobile Documents/com~apple~CloudDocs/.+`)
)

var (
	fileTypes        = set("pdf", "jpeg", "png", "tiff", "heic")
	dirPlaceholders  = set("{year}", "{month}")
	nameplaceholders = set("{date}", "{year}", "{month}", "{issuer}", "{category}", "{label}", "{account?}", "{sender}", "{payment}")
	llmProviders     = set(llm.ProviderOllama, llm.ProviderOpenAICompat)
	modes            = set(ModeDryRun, ModeSupervised, ModeLive)
)

// problems collects validation messages with their key path.
type problems []string

func (p *problems) add(key, format string, a ...any) {
	*p = append(*p, key+": "+fmt.Sprintf(format, a...))
}

func (p *problems) intRange(key string, v, lo, hi int) {
	if v < lo || v > hi {
		p.add(key, "%d is outside %d–%d", v, lo, hi)
	}
}

func (p *problems) durRange(key string, d Duration, lo, hi time.Duration) {
	if d.D() < lo || d.D() > hi {
		p.add(key, "%s is outside %s–%s", d, lo, hi)
	}
}

func (p *problems) positive(key string, d Duration) {
	if d.D() <= 0 {
		p.add(key, "must be a positive duration")
	}
}

// absPath checks a macOS path: absolute and canonical (cleaned, no trailing slash, NFC).
// Symlinks are resolved and compared at startup (§6.7), where the filesystem is available.
func (p *problems) absPath(key, v string, required bool) {
	switch {
	case v == "":
		if required {
			p.add(key, "is required")
		}
	case !path.IsAbs(v):
		p.add(key, "%q must be an absolute path", v)
	case v == "/" || path.Clean(v) != v:
		p.add(key, "%q is not canonical (use %q)", v, path.Clean(v))
	case !norm.NFC.IsNormalString(v) || strings.ContainsRune(v, 0):
		p.add(key, "%q must be NFC without NUL characters", v)
	}
}

// within reports whether p equals dir or lies below it.
func within(p, dir string) bool { return p == dir || strings.HasPrefix(p, dir+"/") }

// validate checks every constraint, fills derived values and returns warnings and problems.
func validate(c *Policy) (warnings []string, out []string) {
	var p problems

	if c.Version != 3 {
		p.add("version", "must be 3, got %d", c.Version)
	}

	// runtime (§7.1). I8: a missing or unknown mode means dry_run.
	r := &c.Runtime
	if !modes[r.Mode] {
		warnings = append(warnings, fmt.Sprintf("runtime.mode %q is unknown; using dry_run (I8)", r.Mode))
		r.Mode = ModeDryRun
	}
	p.durRange("runtime.scan_interval", r.ScanInterval, 10*time.Second, 10*time.Minute)
	p.durRange("runtime.stable_after", r.StableAfter, 10*time.Second, 30*time.Minute)
	p.intRange("runtime.max_files_per_run", r.MaxFilesPerRun, 1, 500)
	p.intRange("runtime.max_file_size_mb", r.MaxFileSizeMB, 1, 500)
	p.intRange("runtime.max_moves_per_hour", r.MaxMovesPerHour, 1, 1000)
	p.intRange("runtime.circuit_breaker.consecutive_errors", r.CircuitBreaker.ConsecutiveErrors, 1, 50)
	p.absPath("runtime.kill_switch_file", r.KillSwitchFile, true)
	if r.MinFreeDiskMB < 100 {
		p.add("runtime.min_free_disk_mb", "%d is below 100", r.MinFreeDiskMB)
	}

	// paths: absolute, canonical, non-overlapping roots.
	roots := []struct{ key, val string }{
		{"paths.inbox", c.Paths.Inbox},
		{"paths.review", c.Paths.Review},
		{"paths.duplicates", c.Paths.Duplicates},
		{"paths.archive_root", c.Paths.ArchiveRoot},
		{"paths.state_dir", c.Paths.StateDir},
		{"paths.rules_repo", c.Paths.RulesRepo},
	}
	for _, rt := range roots {
		p.absPath(rt.key, rt.val, true)
	}
	for i, a := range roots {
		for _, b := range roots[i+1:] {
			if a.val != "" && b.val != "" && (within(a.val, b.val) || within(b.val, a.val)) {
				p.add(a.key, "overlaps %s (%q, %q)", b.key, a.val, b.val)
			}
		}
	}
	for _, f := range c.Paths.ArchiveFolders {
		if _, err := naming.CheckDirOverride(f); err != nil || strings.Contains(f, "/") {
			p.add("paths.archive_folders", "%q must be the name of a folder directly in archive_root (letters, digits, space and . _ ( ) & + ' - only)", f)
		}
	}
	for _, rt := range roots {
		if rt.val != "" && r.KillSwitchFile != "" && within(r.KillSwitchFile, rt.val) {
			p.add("runtime.kill_switch_file", "must not be inside %s", rt.key)
		}
	}
	if !uuidRE.MatchString(c.Paths.ArchiveRootID) {
		p.add("paths.archive_root_id", "%q is not a UUID", c.Paths.ArchiveRootID)
	}
	t := c.Paths.Tools
	for _, tool := range []struct{ key, val string }{
		{"pdfinfo", t.Pdfinfo}, {"pdftotext", t.Pdftotext}, {"pdftoppm", t.Pdftoppm},
		{"tesseract", t.Tesseract}, {"git", t.Git}, {"sips", t.Sips},
	} {
		p.absPath("paths.tools."+tool.key, tool.val, true)
	}

	// control (§17.1).
	p.absPath("control.socket", c.Control.Socket, true)
	if len(c.Control.AllowedUIDs) == 0 {
		p.add("control.allowed_uids", "must not be empty")
	}
	for _, uid := range c.Control.AllowedUIDs {
		if uid <= 0 {
			p.add("control.allowed_uids", "%d is not allowed (no root, no negative uid)", uid)
		}
	}

	// file types and ignore patterns.
	if len(c.FileTypes) == 0 {
		p.add("file_types", "must not be empty")
	}
	seen := map[string]bool{}
	for _, ft := range c.FileTypes {
		if !fileTypes[ft] {
			p.add("file_types", "%q is not one of pdf, jpeg, png, tiff, heic", ft)
		}
		if seen[ft] {
			p.add("file_types", "%q is listed twice", ft)
		}
		seen[ft] = true
	}
	c.IgnoreRE = compileAll(&p, "ignore_patterns", c.IgnorePatterns)

	// extraction.
	e := &c.Extraction
	p.durRange("extraction.timeout", e.Timeout, 5*time.Second, 10*time.Minute)
	p.intRange("extraction.pdf_text_min_chars", e.PDFTextMinChars, 0, 10000)
	p.intRange("extraction.ocr.max_pages", e.OCR.MaxPages, 1, 50)
	p.intRange("extraction.ocr.dpi", e.OCR.DPI, 150, 600)
	if e.OCR.Enabled && len(e.OCR.Languages) == 0 {
		p.add("extraction.ocr.languages", "must not be empty while OCR is enabled")
	}
	for _, l := range e.OCR.Languages {
		if !ocrLanguageRE.MatchString(l) {
			p.add("extraction.ocr.languages", "%q is not a tesseract language code", l)
		}
	}
	p.intRange("extraction.text_head_chars", e.TextHeadChars, 200, 10000)
	if e.DateWindow.PastYears < 0 || e.DateWindow.FutureDays < 0 {
		p.add("extraction.date_window", "past_years and future_days must not be negative")
	}

	// payments: a part of the file name -> bank or card (§11 {payment}).
	for _, name := range sortedKeys(c.Payments) {
		if _, err := naming.CheckNameOverride(name); err != nil || strings.Contains(name, "_") {
			p.add("payments", "%q must be a part of a file name: letters, digits, space and . ( ) & + ' - only", name)
		}
		if k := c.Payments[name]; k != PaymentBank && k != PaymentCard {
			p.add("payments."+name, "%q must be bank or card", k)
		}
	}
	for _, f := range c.ArchiveSync.OldFolders {
		if f == "" || strings.ContainsAny(f, "/\x00") {
			p.add("archive_sync.old_folders", "%q must be the name of one folder", f)
		}
	}

	// clients: client number as printed by the bank -> label (§10.8).
	numbers := map[string]bool{}
	for _, number := range sortedKeys(c.Clients) {
		if !clientNumberRE.MatchString(number) || len(Digits(number)) < 5 || len(Digits(number)) > 20 {
			p.add("clients", "key %q must be a client number of 5–20 digits, with . - or space between them", number)
		} else if numbers[Digits(number)] {
			p.add("clients", "%q is listed twice", number)
		}
		numbers[Digits(number)] = true
		if label := c.Clients[number]; label == "" {
			p.add("clients."+number, "needs a label")
		}
	}

	c.validateContracts(&p)

	// accounts: valid IBAN -> label that the sanitizer leaves unchanged (§11 {account?}).
	for iban, label := range c.Accounts {
		if !extract.ValidIBAN(iban) {
			p.add("accounts", "key %q is not a valid IBAN (uppercase, no spaces)", iban)
		}
		if s, err := naming.Sanitize(label); err != nil || s != label {
			p.add("accounts."+iban, "label %q must pass the sanitizer unchanged (letters, digits, -)", label)
		}
	}

	// name templates and categories (§7.5, §11).
	if len(c.NameTemplates) == 0 {
		p.add("name_templates", "must not be empty")
	}
	for id, tpl := range c.NameTemplates {
		checkTemplate(&p, "name_templates."+id, tpl, nameplaceholders)
		// A file name is one path segment: no separator or NUL, not hidden (§11, I3).
		if strings.Contains(tpl, "{payment}") && (len(c.Payments) == 0 || !strings.Contains(tpl, "{date}")) {
			p.add("name_templates."+id, "{payment} needs {date} (the payment date) and the methods in payments")
		}
		if strings.ContainsAny(placeholderRE.ReplaceAllString(tpl, ""), "/\\\x00") || strings.HasPrefix(tpl, ".") {
			p.add("name_templates."+id, "%q must not contain a slash, a backslash or NUL and must not start with a dot", tpl)
		}
	}
	if len(c.Categories) == 0 {
		p.add("categories", "must not be empty")
	}
	precedence := map[int]string{}
	for _, id := range sortedKeys(c.Categories) {
		cat := c.Categories[id]
		key := "categories." + id
		if !categoryIDRE.MatchString(id) {
			p.add(key, "id must match %s", categoryIDRE)
		}
		checkCategoryDir(&p, key+".dir", cat.Dir)
		switch {
		case cat.SeparateBy != "" && cat.SeparateBy != SeparateByAccount && cat.SeparateBy != SeparateByClient:
			p.add(key+".separate_by", "%q must be account or client", cat.SeparateBy)
		case cat.SeparateBy == SeparateByAccount && len(c.Accounts) == 0:
			p.add(key+".separate_by", "needs your own accounts in accounts")
		case cat.SeparateBy == SeparateByClient && len(c.Clients) == 0:
			p.add(key+".separate_by", "needs your client numbers in clients")
		}
		if !c.Paths.InArchive(cat.Dir) {
			p.add(key+".dir", "%q does not begin with one of paths.archive_folders", cat.Dir)
		}
		if _, ok := c.NameTemplates[cat.Template]; !ok {
			p.add(key+".template", "%q is not a key of name_templates", cat.Template)
		}
		if s, err := naming.Sanitize(cat.Label); err != nil || s != cat.Label {
			p.add(key+".label", "%q must pass the sanitizer unchanged (letters, digits, -)", cat.Label)
		}
		if cat.Description == "" {
			p.add(key+".description", "is required")
		}
		if n := utf8.RuneCountInString(cat.Description); n > 300 {
			p.add(key+".description", "has %d characters, at most 300", n)
		}
		p.intRange(key+".precedence", cat.Precedence, 1, 999)
		if other, dup := precedence[cat.Precedence]; dup {
			p.add(key+".precedence", "%d is also used by %s; precedence must be unique", cat.Precedence, other)
		}
		precedence[cat.Precedence] = id
		if len(cat.SignalTerms) > 30 {
			p.add(key+".signal_terms", "has %d terms, at most 30", len(cat.SignalTerms))
		}
		for _, term := range cat.SignalTerms {
			if n := utf8.RuneCountInString(strings.TrimSpace(term)); n == 0 || n > 60 {
				p.add(key+".signal_terms", "%q must have 1–60 characters", term)
			}
		}
	}

	// classification.
	cl := &c.Classification
	p.absPath("classification.testset_dir", cl.TestsetDir, false)
	p.intRange("classification.archive_match.min_issuer_chars", cl.ArchiveMatch.MinIssuerChars, 3, 40)
	p.intRange("classification.archive_match.ambiguity_lookback_days", cl.ArchiveMatch.AmbiguityLookbackDays, 31, 3650)
	l := &cl.LLM
	if !llmProviders[l.Provider] {
		p.add("classification.llm.provider", "%q is not ollama or openai_compat", l.Provider)
	}
	if _, err := llm.CheckLoopback(l.Endpoint); err != nil {
		p.add("classification.llm.endpoint", "%v (I11)", err)
	}
	if l.Enabled && strings.TrimSpace(l.Model) == "" {
		p.add("classification.llm.model", "is required while the LLM is enabled")
	}
	if llm.IsCloudModel(l.Model) {
		p.add("classification.llm.model", "%q is a cloud model: documents would leave this Mac (G3, I11)", l.Model)
	}
	p.intRange("classification.llm.max_tokens", l.MaxTokens, 64, 4096)
	p.intRange("classification.llm.num_ctx", l.NumCtx, 2048, 131072)
	if l.Temperature < 0 {
		p.add("classification.llm.temperature", "must not be negative")
	}
	p.durRange("classification.llm.timeout", l.Timeout, 10*time.Second, 10*time.Minute)
	p.intRange("classification.llm.max_input_chars", l.MaxInputChars, 500, 50000)
	af := &l.AutoFile
	if af.MinConfidence < 0 || af.MinConfidence > 1 {
		p.add("classification.llm.auto_file.min_confidence", "%v is outside 0–1", af.MinConfidence)
	}
	if af.MinPriorApprovals < 1 {
		p.add("classification.llm.auto_file.min_prior_approvals", "must be at least 1")
	}
	for _, id := range af.Categories {
		if _, ok := c.Categories[id]; !ok {
			p.add("classification.llm.auto_file.categories", "%q is not a category", id)
		}
	}

	// ui (§18). The bind host is the IP literal 127.0.0.1 only (D2, S13).
	u := &c.UI
	if host, port, err := net.SplitHostPort(u.Bind); err != nil {
		p.add("ui.bind", "%q is not host:port", u.Bind)
	} else {
		if host != "127.0.0.1" {
			p.add("ui.bind", "host must be 127.0.0.1, got %q (D2)", host)
		}
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			p.add("ui.bind", "port %q is not 1–65535", port)
		}
	}
	if strings.ContainsFunc(u.ArchiveShownAs, unicode.IsControl) || !utf8.ValidString(u.ArchiveShownAs) {
		p.add("ui.archive_shown_as", "must not contain control characters")
	}
	if loc, err := time.LoadLocation(u.Timezone); err != nil || u.Timezone == "" || u.Timezone == "Local" {
		p.add("ui.timezone", "%q is not an IANA time zone", u.Timezone)
	} else {
		c.Location = loc
	}
	p.intRange("ui.since.max_rows", u.Since.MaxRows, 50, 5000)
	if rs := u.Since.RefreshSeconds; rs != 0 && (rs < 15 || rs > 3600) {
		p.add("ui.since.refresh_seconds", "%d must be 0 (off) or 15–3600", rs)
	}

	// attention.
	p.positive("attention.archive_unavailable_after", c.Attention.ArchiveUnavailableAfter)
	p.positive("attention.llm_unavailable_after", c.Attention.LLMUnavailableAfter)
	p.positive("attention.review_older_than", c.Attention.ReviewOlderThan)

	// archive_sync (§12.7).
	as := &c.ArchiveSync
	p.durRange("archive_sync.interval", as.Interval, time.Minute, 24*time.Hour)
	if as.MaxMissingRatio < 0.01 || as.MaxMissingRatio > 1 {
		p.add("archive_sync.max_missing_ratio", "%v is outside 0.01–1", as.MaxMissingRatio)
	}
	as.IgnoreRE = compileAll(&p, "archive_sync.ignore_patterns", as.IgnorePatterns)

	// ingest (§22.4.2).
	in := &c.Ingest
	if in.Enabled {
		p.absPath("ingest.source", in.Source, true)
		if in.Source != "" && !iCloudSourceRE.MatchString(in.Source) {
			p.add("ingest.source", "must be inside ~admin/Library/Mobile Documents/com~apple~CloudDocs/")
		}
		for _, rt := range roots {
			if in.Source != "" && rt.val != "" && (within(in.Source, rt.val) || within(rt.val, in.Source)) {
				p.add("ingest.source", "overlaps %s", rt.key)
			}
		}
	}
	if d := in.DoneSubdir; d == "" || d == "." || d == ".." || strings.ContainsAny(d, "/\x00") {
		p.add("ingest.done_subdir", "%q must be a single path segment", d)
	}
	p.intRange("ingest.max_files_per_scan", in.MaxFilesPerScan, 1, 500)
	p.positive("ingest.not_downloaded_after", in.NotDownloadedAfter)
	p.positive("ingest.heartbeat_interval", in.HeartbeatInterval)
	if in.StaleAfter.D() <= in.HeartbeatInterval.D() {
		p.add("ingest.stale_after", "%s must be longer than heartbeat_interval %s", in.StaleAfter, in.HeartbeatInterval)
	}

	// secrets (§6.5): default <state_dir>/secrets.yaml.
	if c.Secrets.File == "" && c.Paths.StateDir != "" {
		c.Secrets.File = path.Join(c.Paths.StateDir, "secrets.yaml")
	}
	p.absPath("secrets.file", c.Secrets.File, true)

	return warnings, p
}

// checkCategoryDir: relative, segments non-empty and not "." or "..", only {year}/{month} (§7.1, §11).
func checkCategoryDir(p *problems, key, dir string) {
	if dir == "" {
		p.add(key, "is required")
		return
	}
	if path.IsAbs(dir) || strings.ContainsRune(dir, 0) {
		p.add(key, "%q must be a relative path", dir)
	}
	for _, seg := range strings.Split(dir, "/") {
		if seg == "" || seg == "." || seg == ".." {
			p.add(key, "%q has an empty, \".\" or \"..\" segment", dir)
			break
		}
	}
	checkTemplate(p, key, dir, dirPlaceholders)
}

// checkTemplate: non-empty, balanced braces, only known placeholders.
func checkTemplate(p *problems, key, tpl string, allowed map[string]bool) {
	if tpl == "" {
		p.add(key, "is required")
		return
	}
	for _, ph := range placeholderRE.FindAllString(tpl, -1) {
		if !allowed[ph] {
			p.add(key, "unknown placeholder %s", ph)
		}
	}
	if rest := placeholderRE.ReplaceAllString(tpl, ""); strings.ContainsAny(rest, "{}") {
		p.add(key, "%q has unbalanced braces", tpl)
	}
}

func compileAll(p *problems, key string, patterns []string) []*regexp.Regexp {
	out := make([]*regexp.Regexp, 0, len(patterns))
	for _, s := range patterns {
		re, err := regexp.Compile(s) // RE2 (§7.1)
		if err != nil {
			p.add(key, "%q: %v", s, err)
			continue
		}
		out = append(out, re)
	}
	return out
}

// CategoriesByPrecedence returns the category IDs sorted by precedence, lowest (preferred) first (§7.5).
func (c *Policy) CategoriesByPrecedence() []string {
	ids := sortedKeys(c.Categories)
	sort.SliceStable(ids, func(i, j int) bool { return c.Categories[ids[i]].Precedence < c.Categories[ids[j]].Precedence })
	return ids
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func set(xs ...string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}

// validateContracts: number as printed -> label; several numbers with one label are one contract (§10.8, C264).
func (c *Policy) validateContracts(p *problems) {
	seen := map[string]bool{}
	for _, number := range sortedKeys(c.Contracts) {
		code := Code(number)
		digits := len(digitRE.FindAllString(code, -1))
		switch {
		case !contractRE.MatchString(number) || digits < 5 || len(code) > 30:
			p.add("contracts", "key %q must be a number with at least 5 digits and at most 30 letters and digits, with . - or space between them", number)
		case seen[code]:
			p.add("contracts", "%q is listed twice", number)
		}
		seen[code] = true
		if strings.TrimSpace(c.Contracts[number]) == "" {
			p.add("contracts."+number, "needs a label")
		}
	}
}
