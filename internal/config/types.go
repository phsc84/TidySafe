// Package config loads and validates policy.yaml (SPEC §7) and computes the configuration
// fingerprint (§8.5). Decoding is strict: unknown keys, duplicate keys, a second YAML document
// and every constraint of §7.1 and §22.4.2 are errors. Paths are macOS paths and are checked
// with slash semantics on every platform; filesystem checks (owners, modes, volumes, the archive
// marker) are startup checks (§6.7), not part of loading.
package config

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/text/unicode/norm"
)

// Policy is the decoded policy.yaml. Field names follow §7.1; the yaml tags are the keys.
type Policy struct {
	Version        int                 `yaml:"version"`
	Runtime        Runtime             `yaml:"runtime"`
	Paths          Paths               `yaml:"paths"`
	Control        Control             `yaml:"control"`
	FileTypes      []string            `yaml:"file_types"`
	IgnorePatterns []string            `yaml:"ignore_patterns"`
	Extraction     Extraction          `yaml:"extraction"`
	Accounts       map[string]string   `yaml:"accounts"`
	Payments       map[string]string   `yaml:"payments"` // payment method as in file names → bank or card (§11)
	Clients        map[string]string   `yaml:"clients"`  // client number at a bank → label (§10.8)
	Categories     map[string]Category `yaml:"categories"`
	NameTemplates  map[string]string   `yaml:"name_templates"`
	Classification Classification      `yaml:"classification"`
	UI             UI                  `yaml:"ui"`
	ArchiveSync    ArchiveSync         `yaml:"archive_sync"`
	Attention      Attention           `yaml:"attention"`
	Ingest         Ingest              `yaml:"ingest"`
	Secrets        Secrets             `yaml:"secrets"`

	// Derived during validation.
	IgnoreRE []*regexp.Regexp `yaml:"-"` // compiled ignore_patterns
	Location *time.Location   `yaml:"-"` // ui.timezone
}

// Operating modes (§13). A missing or unknown mode means dry_run (I8).
const (
	ModeDryRun     = "dry_run"
	ModeSupervised = "supervised"
	ModeLive       = "live"
)

type Runtime struct {
	Mode            string         `yaml:"mode"`
	ScanInterval    Duration       `yaml:"scan_interval"`
	StableAfter     Duration       `yaml:"stable_after"`
	MaxFilesPerRun  int            `yaml:"max_files_per_run"`
	MaxFileSizeMB   int            `yaml:"max_file_size_mb"`
	MaxMovesPerHour int            `yaml:"max_moves_per_hour"`
	CircuitBreaker  CircuitBreaker `yaml:"circuit_breaker"`
	KillSwitchFile  string         `yaml:"kill_switch_file"`
	MinFreeDiskMB   int            `yaml:"min_free_disk_mb"`
}

type CircuitBreaker struct {
	ConsecutiveErrors int `yaml:"consecutive_errors"`
}

type Paths struct {
	Inbox         string `yaml:"inbox"`
	Review        string `yaml:"review"`
	Duplicates    string `yaml:"duplicates"`
	ArchiveRoot   string `yaml:"archive_root"`
	ArchiveRootID string `yaml:"archive_root_id"`
	// ArchiveFolders limits the archive to these folders directly below archive_root (C41);
	// empty: all of it.
	ArchiveFolders []string `yaml:"archive_folders"`
	StateDir       string   `yaml:"state_dir"`
	RulesRepo      string   `yaml:"rules_repo"`
	Tools          Tools    `yaml:"tools"`
}

// Values of payments.
const (
	PaymentBank = "bank" // the payment date is not known when the invoice arrives
	PaymentCard = "card" // charged at the date printed on the invoice
)

// HasPayment reports whether documents of the category are named by payment date and method
// (its name template contains {payment}, §11, C44). Their document date is the payment date.
func (c *Policy) HasPayment(category string) bool {
	return strings.Contains(c.NameTemplates[c.Categories[category].Template], "{payment}")
}

// LiveDir is dir without the folders the user moves old documents to (archive_sync.old_folders):
// "Bank/_old/2024" teaches the same as "Bank/2024" (§12.7, C44).
func (c *Policy) LiveDir(dir string) string {
	if len(c.ArchiveSync.OldFolders) == 0 {
		return dir
	}
	segs := strings.Split(dir, "/")
	out := segs[:0:0]
	for _, s := range segs {
		old := false
		for _, o := range c.ArchiveSync.OldFolders {
			old = old || strings.EqualFold(norm.NFC.String(o), norm.NFC.String(s))
		}
		if !old {
			out = append(out, s)
		}
	}
	return strings.Join(out, "/")
}

// InArchive reports whether a folder relative to archive_root, or a folder template, belongs to
// the archive: everything TidySafe reads, files or learns there (§7.1 archive_folders). The
// comparison is NFC and case-insensitive, like APFS.
func (p Paths) InArchive(dir string) bool {
	if len(p.ArchiveFolders) == 0 {
		return true
	}
	first, _, _ := strings.Cut(norm.NFC.String(dir), "/")
	for _, f := range p.ArchiveFolders {
		if strings.EqualFold(norm.NFC.String(f), first) {
			return true
		}
	}
	return false
}

type Tools struct {
	Pdfinfo   string `yaml:"pdfinfo"`
	Pdftotext string `yaml:"pdftotext"`
	Pdftoppm  string `yaml:"pdftoppm"`
	Tesseract string `yaml:"tesseract"`
	Git       string `yaml:"git"`
	Sips      string `yaml:"sips"`
}

type Control struct {
	Socket      string `yaml:"socket"`
	AllowedUIDs []int  `yaml:"allowed_uids"`
}

type Extraction struct {
	Timeout         Duration   `yaml:"timeout"`
	PDFTextMinChars int        `yaml:"pdf_text_min_chars"`
	OCR             OCR        `yaml:"ocr"`
	TextHeadChars   int        `yaml:"text_head_chars"`
	QRBill          QRBill     `yaml:"qr_bill"`
	DateWindow      DateWindow `yaml:"date_window"`
}

type OCR struct {
	Enabled   bool     `yaml:"enabled"`
	Languages []string `yaml:"languages"`
	MaxPages  int      `yaml:"max_pages"`
	DPI       int      `yaml:"dpi"`
}

type QRBill struct {
	Enabled bool `yaml:"enabled"`
}

type DateWindow struct {
	PastYears  int `yaml:"past_years"`
	FutureDays int `yaml:"future_days"`
}

// Category is one entry of categories (§7.5).
type Category struct {
	Dir         string   `yaml:"dir"`
	Template    string   `yaml:"template"`
	Label       string   `yaml:"label"`
	Description string   `yaml:"description"`
	Precedence  int      `yaml:"precedence"`
	SignalTerms []string `yaml:"signal_terms"`
	SeparateBy  string   `yaml:"separate_by"` // "", account or client: whose folders it uses (§10.8)
	// TaxYear: {year} of the folder is the year the document is about, not that of its date (C58).
	TaxYear bool `yaml:"tax_year"`
}

// Values of categories.<id>.separate_by.
const (
	SeparateByAccount = "account"
	SeparateByClient  = "client"
)

// Digits are the digits of a client number, without its separators.
func Digits(number string) string {
	return strings.NewReplacer(".", "", "-", "", " ", "").Replace(number)
}

type Classification struct {
	TestsetDir   string       `yaml:"testset_dir"`
	ArchiveMatch ArchiveMatch `yaml:"archive_match"`
	LLM          LLM          `yaml:"llm"`
}

type ArchiveMatch struct {
	Enabled               bool `yaml:"enabled"`
	MinIssuerChars        int  `yaml:"min_issuer_chars"`
	AmbiguityLookbackDays int  `yaml:"ambiguity_lookback_days"`
}

type LLM struct {
	Enabled         bool     `yaml:"enabled"`
	Provider        string   `yaml:"provider"`
	Endpoint        string   `yaml:"endpoint"`
	Model           string   `yaml:"model"`
	ModelDigest     string   `yaml:"model_digest"`
	DisableThinking bool     `yaml:"disable_thinking"`
	MaxTokens       int      `yaml:"max_tokens"`
	Temperature     float64  `yaml:"temperature"`
	Seed            int      `yaml:"seed"`
	NumCtx          int      `yaml:"num_ctx"`
	Timeout         Duration `yaml:"timeout"`
	MaxInputChars   int      `yaml:"max_input_chars"`
	AutoFile        AutoFile `yaml:"auto_file"`
}

type AutoFile struct {
	Enabled           bool     `yaml:"enabled"`
	MinConfidence     float64  `yaml:"min_confidence"`
	Categories        []string `yaml:"categories"`
	MinPriorApprovals int      `yaml:"min_prior_approvals"`
}

type UI struct {
	Bind          string `yaml:"bind"`
	Timezone      string `yaml:"timezone"`
	MaskSensitive bool   `yaml:"mask_sensitive"`
	// ArchiveShownAs is archive_root as the user sees it, e.g. a network drive on the PC; "": as
	// on the Mac. Only for display.
	ArchiveShownAs string `yaml:"archive_shown_as"`
	Since          Since  `yaml:"since"`
	// Not used any more, still accepted, so that existing settings stay valid: SSHHost named the Mac in
	// the vim commands of the web pages (until C132), Username was their login, and API switched the
	// summary for the notifications on (until C137).
	SSHHost  string `yaml:"ssh_host"`
	Username string `yaml:"username"`
	API      API    `yaml:"api"`
}

type Since struct {
	MaxRows        int `yaml:"max_rows"`
	RefreshSeconds int `yaml:"refresh_seconds"`
}

// API: see UI.
type API struct {
	Enabled          bool `yaml:"enabled"`
	RateLimitPerHour int  `yaml:"rate_limit_per_hour"`
}

type Attention struct {
	ArchiveUnavailableAfter Duration `yaml:"archive_unavailable_after"`
	LLMUnavailableAfter     Duration `yaml:"llm_unavailable_after"`
	ReviewOlderThan         Duration `yaml:"review_older_than"`
}

type ArchiveSync struct {
	Enabled         bool     `yaml:"enabled"`
	Interval        Duration `yaml:"interval"`
	Learn           bool     `yaml:"learn"`
	MaxMissingRatio float64  `yaml:"max_missing_ratio"`
	OldFolders      []string `yaml:"old_folders"` // names of folders for old documents, e.g. _old (C44)
	IgnorePatterns  []string `yaml:"ignore_patterns"`

	IgnoreRE []*regexp.Regexp `yaml:"-"`
}

// Ingest configures the iCloud ingest agent (§22.4.2).
type Ingest struct {
	Enabled            bool     `yaml:"enabled"`
	Source             string   `yaml:"source"`
	DoneSubdir         string   `yaml:"done_subdir"`
	ScanInterval       Duration `yaml:"scan_interval"`
	StableAfter        Duration `yaml:"stable_after"`
	MaxFilesPerScan    int      `yaml:"max_files_per_scan"`
	NotDownloadedAfter Duration `yaml:"not_downloaded_after"`
	HeartbeatInterval  Duration `yaml:"heartbeat_interval"`
	StaleAfter         Duration `yaml:"stale_after"`
}

type Secrets struct {
	File string `yaml:"file"`
}

// Duration is a YAML duration written as a Go duration string ("60s", "15m", "168h").
// Bare numbers are rejected, so "60" can never mean 60 nanoseconds.
type Duration time.Duration

// D returns the value as a time.Duration.
func (d Duration) D() time.Duration { return time.Duration(d) }

func (d Duration) String() string { return time.Duration(d).String() }

// UnmarshalYAML accepts only string scalars that time.ParseDuration understands.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.Tag != "!!str" {
		return fmt.Errorf("line %d: duration must be a string such as \"60s\", got %q", n.Line, n.Value)
	}
	v, err := time.ParseDuration(n.Value)
	if err != nil {
		return fmt.Errorf("line %d: %w", n.Line, err)
	}
	*d = Duration(v)
	return nil
}
