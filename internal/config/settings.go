package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Settings as the user edits them on the PC (§7.4, §17.2, C136): single values by key, problems with
// their line, and which changes the daemon cannot take over by itself.

// when says how a changed setting gets into force.
type when int

const (
	byReload    when = iota // the daemon takes it over by itself
	byInstaller             // install.sh has to run
	byMode                  // runtime.mode: installer only between dry_run and another mode (C51)
	byEnabling              // installer only when it is switched on
)

// settings lists every key of §7.1 and §22.4.2. A test fails if one is missing, so a new key cannot be
// forgotten.
var settings = map[string]when{
	"version": byReload,

	"runtime.mode":                               byMode,
	"runtime.scan_interval":                      byReload,
	"runtime.stable_after":                       byReload,
	"runtime.max_files_per_run":                  byReload,
	"runtime.max_file_size_mb":                   byReload,
	"runtime.max_moves_per_hour":                 byReload,
	"runtime.circuit_breaker.consecutive_errors": byReload,
	"runtime.kill_switch_file":                   byReload,
	"runtime.min_free_disk_mb":                   byReload,

	// Read only at start (§7.4).
	"paths.inbox":           byInstaller,
	"paths.review":          byInstaller,
	"paths.duplicates":      byInstaller,
	"paths.archive_root":    byInstaller,
	"paths.archive_root_id": byInstaller,
	"paths.archive_folders": byInstaller,
	"paths.state_dir":       byInstaller,
	"paths.rules_repo":      byInstaller,
	"paths.tools.pdfinfo":   byInstaller,
	"paths.tools.pdftotext": byInstaller,
	"paths.tools.pdftoppm":  byInstaller,
	"paths.tools.tesseract": byInstaller,
	"paths.tools.git":       byInstaller,
	"paths.tools.sips":      byInstaller,
	"control.socket":        byInstaller,
	"control.allowed_uids":  byInstaller,
	"secrets.file":          byInstaller,
	"ui.bind":               byInstaller, // also in the firewall and SSH rules

	"file_types":                         byReload,
	"ignore_patterns":                    byReload,
	"extraction.timeout":                 byReload,
	"extraction.pdf_text_min_chars":      byReload,
	"extraction.ocr.enabled":             byReload,
	"extraction.ocr.languages":           byReload,
	"extraction.ocr.max_pages":           byReload,
	"extraction.ocr.dpi":                 byReload,
	"extraction.text_head_chars":         byReload,
	"extraction.qr_bill.enabled":         byReload,
	"extraction.date_window.past_years":  byReload,
	"extraction.date_window.future_days": byReload,

	"accounts":       byReload,
	"payments":       byReload,
	"clients":        byReload,
	"categories":     byReload,
	"name_templates": byReload,

	"classification.testset_dir":                           byReload,
	"classification.archive_match.enabled":                 byReload,
	"classification.archive_match.min_issuer_chars":        byReload,
	"classification.archive_match.ambiguity_lookback_days": byReload,
	"classification.llm.enabled":                           byReload,
	"classification.llm.provider":                          byInstaller, // the model is copied and pinned (C119, C123)
	"classification.llm.endpoint":                          byReload,
	"classification.llm.model":                             byInstaller,
	"classification.llm.model_digest":                      byInstaller,
	"classification.llm.disable_thinking":                  byReload,
	"classification.llm.max_tokens":                        byReload,
	"classification.llm.temperature":                       byReload,
	"classification.llm.seed":                              byReload,
	"classification.llm.num_ctx":                           byReload,
	"classification.llm.timeout":                           byReload,
	"classification.llm.max_input_chars":                   byReload,
	"classification.llm.auto_file.enabled":                 byReload,
	"classification.llm.auto_file.min_confidence":          byReload,
	"classification.llm.auto_file.categories":              byReload,
	"classification.llm.auto_file.min_prior_approvals":     byReload,

	"ui.username":                byReload,
	"ui.timezone":                byReload,
	"ui.mask_sensitive":          byReload,
	"ui.archive_shown_as":        byReload,
	"ui.ssh_host":                byReload,
	"ui.since.max_rows":          byReload,
	"ui.since.refresh_seconds":   byReload,
	"ui.api.enabled":             byEnabling, // needs a token
	"ui.api.rate_limit_per_hour": byReload,

	"archive_sync.enabled":           byReload,
	"archive_sync.interval":          byReload,
	"archive_sync.learn":             byReload,
	"archive_sync.max_missing_ratio": byReload,
	"archive_sync.old_folders":       byReload,
	"archive_sync.ignore_patterns":   byReload,

	"attention.archive_unavailable_after": byReload,
	"attention.llm_unavailable_after":     byReload,
	"attention.review_older_than":         byReload,

	"ingest.enabled":              byReload,
	"ingest.source":               byInstaller, // the folder may have to be created
	"ingest.done_subdir":          byReload,
	"ingest.scan_interval":        byReload,
	"ingest.stable_after":         byReload,
	"ingest.max_files_per_scan":   byReload,
	"ingest.not_downloaded_after": byReload,
	"ingest.heartbeat_interval":   byReload,
	"ingest.stale_after":          byReload,
}

// leaves calls fn for every setting of p; maps and lists are one setting each.
func leaves(p *Policy, fn func(key string, v reflect.Value)) {
	var walk func(prefix string, v reflect.Value)
	walk = func(prefix string, v reflect.Value) {
		for i := range v.NumField() {
			name, _, _ := strings.Cut(v.Type().Field(i).Tag.Get("yaml"), ",")
			if name == "-" || name == "" {
				continue
			}
			if f := v.Field(i); f.Kind() == reflect.Struct {
				walk(prefix+name+".", f)
			} else {
				fn(prefix+name, f)
			}
		}
	}
	walk("", reflect.ValueOf(p).Elem())
}

// Changed compares two policies: the keys that differ, and those of them that need the installer (§7.4).
func Changed(old, next *Policy) (changed, installer []string) {
	was := map[string]reflect.Value{}
	leaves(old, func(key string, v reflect.Value) { was[key] = v })
	changed, installer = []string{}, []string{}
	leaves(next, func(key string, v reflect.Value) {
		o := was[key]
		if (v.Kind() == reflect.Slice || v.Kind() == reflect.Map) && v.Len() == 0 && o.Len() == 0 {
			return // nil and empty mean the same
		}
		if reflect.DeepEqual(o.Interface(), v.Interface()) {
			return
		}
		changed = append(changed, key)
		switch settings[key] {
		case byInstaller:
			installer = append(installer, key)
		case byMode:
			if o.String() == ModeDryRun || !modes[o.String()] || v.String() == ModeDryRun { // unknown: dry_run (I8)
				installer = append(installer, key)
			}
		case byEnabling:
			if v.Bool() {
				installer = append(installer, key)
			}
		}
	})
	sort.Strings(changed)
	sort.Strings(installer)
	return changed, installer
}

// ErrUnknownKey: Value was asked for something that is not a setting.
var ErrUnknownKey = errors.New("config: not a setting")

// ParseLoose decodes a policy without checking the values: the installer reads the file while it is
// still being filled in, and a file that is not valid can still be compared.
func ParseLoose(data []byte) (*Policy, error) {
	p := Default()
	if err := yaml.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalid, decodeProblem(err))
	}
	if p.Secrets.File == "" && p.Paths.StateDir != "" {
		p.Secrets.File = path.Join(p.Paths.StateDir, "secrets.yaml")
	}
	return &p, nil
}

// Value is one setting as text for install.sh (§17.2): a list has one entry per line, a map its values,
// sorted by key.
func (c *Policy) Value(key string) ([]string, error) {
	var out []string
	found := false
	leaves(c, func(k string, v reflect.Value) {
		if k != key {
			return
		}
		found = true
		switch v.Kind() {
		case reflect.Slice:
			for i := range v.Len() {
				out = append(out, fmt.Sprint(v.Index(i).Interface()))
			}
		case reflect.Map:
			if v.Type().Elem().Kind() != reflect.String {
				found = false // categories have no single value
				return
			}
			keys := v.MapKeys()
			sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
			for _, mk := range keys {
				out = append(out, v.MapIndex(mk).String())
			}
		default:
			out = append(out, fmt.Sprint(v.Interface()))
		}
	})
	if !found {
		return nil, fmt.Errorf("%w: %s", ErrUnknownKey, key)
	}
	return out, nil
}

// Problem is one thing wrong with an edited policy. Line is 0 if there is none, e.g. for a missing key.
type Problem struct {
	Line int    `json:"line"`
	Key  string `json:"key"`
	Text string `json:"text"`
}

var yamlLineRE = regexp.MustCompile(`^(?:yaml: )?line (\d+): (.*)$`)

// Check parses and validates an edited policy as the daemon does and finds the line of each problem.
// Unlike the daemon, which falls back to dry_run (I8), it refuses an unknown mode: here it is a typing
// error somebody can correct.
func Check(data []byte) (*Policy, []Problem) {
	at := lineFinder(data)
	l, err := Parse(data)
	var out []Problem
	if raw := rawMode(data); raw != "" && !modes[raw] {
		out = append(out, Problem{Line: at("runtime.mode"), Key: "runtime.mode",
			Text: raw + " is not a mode. Possible: " + strings.Join([]string{ModeDryRun, ModeSupervised, ModeLive}, ", ")})
	}
	if err == nil {
		if len(out) > 0 {
			return nil, out
		}
		return l.Policy, nil
	}
	var ve *ValidationError
	if !errors.As(err, &ve) {
		return nil, append(out, Problem{Text: err.Error()})
	}
	for _, p := range ve.Problems {
		if strings.HasPrefix(p, "yaml: ") || p == "the policy is empty" || p == "the policy must be a single YAML document" {
			out = append(out, decodeProblems(data, p)...)
			continue
		}
		key, text, ok := strings.Cut(p, ": ")
		if !ok {
			key, text = "", p
		}
		out = append(out, Problem{Line: at(key), Key: key, Text: text})
	}
	sort.SliceStable(out, func(i, j int) bool { // without a line at the end
		a, b := out[i].Line, out[j].Line
		return a != 0 && (b == 0 || a < b)
	})
	return nil, out
}

// decodeProblems splits the errors of the decoder, which have their line in the text.
func decodeProblems(data []byte, text string) []Problem {
	p := Default()
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	list := []string{text}
	var te *yaml.TypeError
	if err := dec.Decode(&p); errors.As(err, &te) {
		list = te.Errors
	} else if err != nil && !errors.Is(err, io.EOF) {
		list = []string{err.Error()}
	}
	var out []Problem
	for _, t := range list {
		pr := Problem{Text: strings.TrimPrefix(t, "yaml: ")}
		if m := yamlLineRE.FindStringSubmatch(t); m != nil {
			pr.Line, _ = strconv.Atoi(m[1])
			pr.Text = m[2]
		}
		out = append(out, pr)
	}
	return out
}

func rawMode(data []byte) string {
	var raw struct {
		Runtime struct {
			Mode string `yaml:"mode"`
		} `yaml:"runtime"`
	}
	if yaml.Unmarshal(data, &raw) != nil {
		return ""
	}
	return raw.Runtime.Mode
}

// lineFinder returns the line of a key such as "categories.rechnung.dir": of the deepest part that is in
// the file, or 0 if a part of the key is missing. Keys of maps may contain dots.
func lineFinder(data []byte) func(key string) int {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) == 0 {
		return func(string) int { return 0 }
	}
	return func(key string) int {
		n, line := doc.Content[0], 0
	next:
		for key != "" {
			if n.Kind != yaml.MappingNode {
				return line
			}
			for i := 0; i+1 < len(n.Content); i += 2 {
				k := n.Content[i]
				if rest, ok := strings.CutPrefix(key, k.Value); ok && k.Value != "" && (rest == "" || rest[0] == '.') {
					line, n, key = k.Line, n.Content[i+1], strings.TrimPrefix(rest, ".")
					continue next
				}
			}
			return 0
		}
		return line
	}
}
