package ui

import (
	"database/sql"
	"fmt"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/rules"
)

// Rules and Config: read-only pages about the configuration in force (§18.5).

type ruleRow struct {
	ID, Category, Issuer, Conditions, LastHit, Origin, OriginLink string
	Enabled                                                       bool
	Priority, Hits                                                int
}

type rulesBody struct {
	Edit    editHint
	Refused string
	Rows    []ruleRow
}

type ruleBody struct {
	ruleRow
	Facts  []fact
	Recent []matchedRow
	Masked bool
}

type matchedRow struct{ ID, Name, When string }

// refusedRules: rules.yaml was refused and nothing was loaded since.
const refusedRules = `json_extract(e.data, '$.file') = 'rules.yaml'
	AND e.seq > COALESCE((SELECT MAX(seq) FROM events WHERE event = 'config_loaded'), 0)`

// refusedPolicy: policy.yaml was refused and the problem is still there (§19.3).
const refusedPolicy = `json_extract(e.data, '$.file') <> 'rules.yaml' AND EXISTS (SELECT 1 FROM attention WHERE kind = 'config_rejected')`

func rulePriority(r rules.Rule) int {
	if r.Priority == nil {
		return 0
	}
	return *r.Priority
}

func newRuleRow(db *sql.DB, p *config.Policy, show func(string) string, r rules.Rule) (ruleRow, error) {
	row := ruleRow{ID: r.ID, Category: r.Set.Category, Issuer: show(r.Set.Issuer), Conditions: show(r.Match.String()), LastHit: "never",
		Enabled: r.Enabled != nil && *r.Enabled, Priority: rulePriority(r), Origin: orDash(r.Meta.CreatedBy)}
	if c, ok := p.Categories[r.Set.Category]; ok {
		row.Category = c.Label
	}
	if r.Meta.Origin != "" {
		row.Origin = show(r.Meta.Origin)
		if reviewIDRE.MatchString(r.Meta.Origin) {
			row.OriginLink = "/waiting/" + r.Meta.Origin
		}
	}
	err := each(db, `SELECT hits, COALESCE(last_hit, '') FROM rule_hits WHERE rule_id = ?`, func(rows *sql.Rows) error {
		var last string
		err := rows.Scan(&row.Hits, &last)
		row.LastHit = localTime(last, p.Location)
		return err
	}, r.ID)
	return row, err
}

func (s *Server) rulesPage(w http.ResponseWriter, r *http.Request, user string) {
	v := s.b.View()
	show := masker(v.Policy, r)
	list := append([]rules.Rule(nil), v.Rules...)
	sort.SliceStable(list, func(i, j int) bool { // the order of evaluation (§10.1)
		a, b := rulePriority(list[i]), rulePriority(list[j])
		return a < b || a == b && list[i].ID < list[j].ID
	})
	b := rulesBody{Edit: newEditHint(v.Policy, path.Join(v.Policy.Paths.RulesRepo, pipeline.RulesFile), "tidysafe", "The command asks for your Mac password.")}
	if err := s.b.Read(func(db *sql.DB) error {
		for _, rule := range list {
			row, err := newRuleRow(db, v.Policy, show, rule)
			if err != nil {
				return err
			}
			b.Rows = append(b.Rows, row)
		}
		var err error
		b.Refused, err = lastRefusal(db, v.Policy, show, refusedRules)
		return err
	}); err != nil {
		s.unavailable(w, r, user, "Rules", err)
		return
	}
	s.render(w, r, http.StatusOK, "rules", "/rules", user, page{Title: "Rules", Crumb: "Rules",
		Desc: "Rules go before everything TidySafe has learned.", Body: b})
}

func (s *Server) rulePage(w http.ResponseWriter, r *http.Request, user string) {
	v := s.b.View()
	p := v.Policy
	var rule *rules.Rule
	for i := range v.Rules {
		if v.Rules[i].ID == r.PathValue("id") {
			rule = &v.Rules[i]
		}
	}
	if rule == nil {
		s.message(w, r, user, http.StatusNotFound, "Page not found", "There is no rule with this ID.")
		return
	}
	mask := masker(p, r)
	var b ruleBody
	show := func(t string) string {
		out := mask(t)
		b.Masked = b.Masked || out != t
		return out
	}
	if err := s.b.Read(func(db *sql.DB) error {
		var err error
		if b.ruleRow, err = newRuleRow(db, p, show, *rule); err != nil {
			return err
		}
		return each(db, `SELECT e.file_id, MAX(e.ts), COALESCE(f.original_name, '') FROM events e LEFT JOIN files f ON f.file_id = e.file_id
			WHERE e.event = 'classification' AND json_extract(e.data, '$.rule_id') = ? GROUP BY e.file_id ORDER BY MAX(e.seq) DESC LIMIT 10`,
			func(rows *sql.Rows) error {
				var id, ts, name string
				err := rows.Scan(&id, &ts, &name)
				b.Recent = append(b.Recent, matchedRow{ID: id, Name: show(name), When: localTime(ts, p.Location)})
				return err
			}, rule.ID)
	}); err != nil {
		s.unavailable(w, r, user, "Rules", err)
		return
	}
	b.Facts = []fact{{"Active", yesNo(b.Enabled)}, {"Order", strconv.Itoa(b.Priority) + " (the lower number goes first)"}, {"Conditions", b.Conditions},
		{"Category", b.Category}, {"Sender", b.Issuer}}
	if d := rule.Date; d != nil {
		b.Facts = append(b.Facts, fact{"Date", show(d.Regex) + " as " + d.Format})
	}
	if rule.Meta.Note != "" {
		b.Facts = append(b.Facts, fact{"Note", show(rule.Meta.Note)})
	}
	if rule.Meta.CreatedAt != "" {
		b.Facts = append(b.Facts, fact{"Created", ruleTime(rule.Meta.CreatedAt, p.Location)})
	}
	b.Facts = append(b.Facts, fact{"Used", strconv.Itoa(b.Hits)}, fact{"Last used", b.LastHit})
	s.render(w, r, http.StatusOK, "rule", "/rules", user, page{Title: "Rule " + rule.ID, Crumb: rule.ID, Parent: &navItem{Name: "Rules", Path: "/rules"},
		Desc: "What the rule says and the documents it decided.", Body: b})
}

// ruleTime is the time in the meta of a rule; the user can edit it, so another text stays as it is.
func ruleTime(ts string, loc *time.Location) string {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return ts
	}
	return t.In(loc).Format(timeFormat)
}

// --- config ---

type configSection struct {
	ID, Title string
	Rows      []fact
}

// Wide: sections with long lists take the full width (C109).
func (c configSection) Wide() bool {
	return c.ID == "reading" || c.ID == "paths" || c.ID == "fingerprint"
}

type categoryRow struct {
	ID, Label, Dir, Name, Signals string
	Precedence                    int
}

// editHint says where a settings file is and how to edit it (C49). The pages cannot change the
// settings: the daemon's user has no right to write the policy (I6).
type editHint struct{ Path, Command, Note string }

// newEditHint builds the vim command for a file; user is the owner if it is not the admin user.
// The locale keeps umlauts intact over SSH.
func newEditHint(p *config.Policy, file, user, note string) editHint {
	quoted := file
	if strings.ContainsFunc(file, func(r rune) bool {
		return !strings.ContainsRune("/._-", r) && !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		quoted = "'" + strings.ReplaceAll(file, "'", `'\''`) + "'"
	}
	cmd := "LANG=en_US.UTF-8 vim " + quoted
	if user != "" {
		cmd = "cd / && sudo -H -u " + user + " env " + cmd
	}
	if p.UI.SSHHost != "" {
		cmd = "ssh -t " + p.UI.SSHHost + ` "` + cmd + `"`
	}
	return editHint{Path: file, Command: cmd, Note: appliesText + note}
}

const appliesText = "A saved change applies by itself within about a minute. If something in it is wrong, this page says so and the old version stays in force. "

type configBody struct {
	Mode       string // in force
	Modes      []modeRow
	PolicyPath string
	Refused    string
	Sections   []configSection
	Categories []categoryRow
	Masked     bool
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// dur is a duration without zero parts: "15m", not "15m0s".
func dur(d config.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

func (s *Server) configPage(w http.ResponseWriter, r *http.Request, user string) {
	v := s.b.View()
	p := v.Policy
	mask := masker(p, r)
	var b configBody
	show := func(t string) string {
		out := mask(t)
		b.Masked = b.Masked || out != t
		return out
	}
	if err := s.b.Read(func(db *sql.DB) error {
		var err error
		b.Refused, err = lastRefusal(db, p, show, refusedPolicy)
		return err
	}); err != nil {
		s.unavailable(w, r, user, "Settings", err)
		return
	}
	b.Mode, b.Modes, b.PolicyPath = p.Runtime.Mode, modeRows(p.Runtime.Mode), s.policy
	b.Sections = configSections(p, v.Fingerprint, v.FingerprintOf, show)
	for id, c := range p.Categories {
		dir := c.Dir
		if c.SeparateBy != "" {
			dir = "one folder per " + c.SeparateBy
		}
		b.Categories = append(b.Categories, categoryRow{ID: id, Label: c.Label, Dir: dir, Name: p.NameTemplates[c.Template],
			Precedence: c.Precedence, Signals: orDash(strings.Join(c.SignalTerms, "\n"))})
	}
	sort.Slice(b.Categories, func(i, j int) bool {
		x, y := b.Categories[i], b.Categories[j]
		return x.Precedence < y.Precedence || x.Precedence == y.Precedence && x.ID < y.ID
	})
	s.render(w, r, http.StatusOK, "config", "/settings", user, page{Title: "Settings", Crumb: "Settings",
		Desc: "The settings in force. This page changes nothing; the steps to change them are below the mode.", Body: b})
}

// configSections lists the policy for the user. Secrets are not part of the policy (§6.5), only
// the path of their file is.
func configSections(p *config.Policy, fingerprint string, in config.FingerprintInput, show func(string) string) []configSection {
	rt, ex, am, l := p.Runtime, p.Extraction, p.Classification.ArchiveMatch, p.Classification.LLM
	ing, as, at := p.Ingest, p.ArchiveSync, p.Attention
	num := strconv.Itoa
	list := func(s []string) string { return orDash(strings.Join(s, "\n")) } // one entry per line (C109)

	var accounts []string
	for iban, label := range p.Accounts {
		accounts = append(accounts, label+": "+show(iban))
	}
	sort.Strings(accounts)
	var clients []string
	for _, label := range p.Clients { // the numbers stay on the Mac
		clients = append(clients, label)
	}
	sort.Strings(clients)
	var payments []string
	for name, kind := range p.Payments {
		payments = append(payments, name+" ("+kind+")")
	}
	sort.Strings(payments)
	auto := "never"
	if l.AutoFile.Enabled {
		auto = fmt.Sprintf("from confidence %g and %d approvals, in %s", l.AutoFile.MinConfidence, l.AutoFile.MinPriorApprovals, list(l.AutoFile.Categories))
	}
	compares := "never"
	if as.Enabled {
		compares = "every " + dur(as.Interval)
	}
	folders := "all"
	if len(p.Paths.ArchiveFolders) > 0 {
		folders = show(strings.Join(p.Paths.ArchiveFolders, "\n"))
	}
	ingest := []fact{{"Enabled", yesNo(ing.Enabled)}}
	if ing.Enabled {
		ingest = append(ingest, fact{"Folder", show(ing.Source)}, fact{"Uploaded files go to", ing.DoneSubdir},
			fact{"Scan", "every " + dur(ing.ScanInterval) + ", files unchanged for " + dur(ing.StableAfter)},
			fact{"Agent missing after", dur(ing.StaleAfter)})
	}
	return []configSection{ // first the pairs, then the wide ones, so that no gap stays open (C129)
		{"runtime", "Limits", []fact{{"Scan", "every " + dur(rt.ScanInterval) + ", files unchanged for " + dur(rt.StableAfter)},
			{"Files per run", num(rt.MaxFilesPerRun)}, {"Moves per hour", num(rt.MaxMovesPerHour)}, {"Largest file", num(rt.MaxFileSizeMB) + " MB"},
			{"Stops after", num(rt.CircuitBreaker.ConsecutiveErrors) + " errors in a row"}, {"Free disk", "at least " + num(rt.MinFreeDiskMB) + " MB"},
			{"File types", list(p.FileTypes)}}},
		{"llm", "Language model", []fact{{"Enabled", yesNo(l.Enabled)}, {"Server", l.Provider + " at " + l.Endpoint}, {"Model", orDash(l.Model)},
			{"Limits", fmt.Sprintf("%d characters in, %d tokens out, %s", l.MaxInputChars, l.MaxTokens, dur(l.Timeout))},
			{"Context", num(l.NumCtx) + " tokens"}, {"Temperature, seed", fmt.Sprintf("%g, %d", l.Temperature, l.Seed)},
			{"Thinking", map[bool]string{true: "off", false: "as the model does"}[l.DisableThinking]}, {"Files on its own", auto}}},
		{"archive", "Learning from the archive", []fact{{"Files like the last one", yesNo(am.Enabled)},
			{"Sender in the text", "at least " + num(am.MinIssuerChars) + " characters"}, {"Looks back", num(am.AmbiguityLookbackDays) + " days"},
			{"Compares the archive", compares}, {"Learns from your moves", yesNo(as.Learn)},
			{"Missing at once", fmt.Sprintf("at most %g %%", as.MaxMissingRatio*100)}}},
		{"attention", "Attention", []fact{{"Archive not available", "after " + dur(at.ArchiveUnavailableAfter)},
			{"Language model not available", "after " + dur(at.LLMUnavailableAfter)}, {"Review items", "older than " + dur(at.ReviewOlderThan)}}},
		{"ingest", "Uploads", ingest},
		{"ui", "Web UI", []fact{{"Address", p.UI.Bind}, {"Time zone", p.UI.Timezone}, {"Hides IBANs", yesNo(p.UI.MaskSensitive)},
			{"Refresh", num(p.UI.Since.RefreshSeconds) + " s"}}},
		{"paths", "Paths", []fact{{"Inbox", show(p.Paths.Inbox)}, {"Review", show(p.Paths.Review)}, {"Duplicates", show(p.Paths.Duplicates)},
			{"Archive", show(p.Paths.ArchiveRoot)}, {"Archive folders", folders}, {"State", show(p.Paths.StateDir)}, {"Rules", show(p.Paths.RulesRepo)},
			{"Kill switch", show(rt.KillSwitchFile)}, {"Secrets", show(p.Secrets.File)}}},
		{"reading", "Reading documents", []fact{{"OCR", yesNo(ex.OCR.Enabled)}, {"OCR languages", list(ex.OCR.Languages)}, {"OCR pages", num(ex.OCR.MaxPages)},
			{"Dates", fmt.Sprintf("%d years back, %d days ahead", ex.DateWindow.PastYears, ex.DateWindow.FutureDays)},
			{"Own accounts", list(accounts)}, {"Own client numbers", list(clients)},
			{"Payment methods", list(payments)}}},
		{"fingerprint", "Fingerprint", []fact{{"Fingerprint", orDash(fingerprint)}, {"policy.yaml", orDash(in.PolicySHA256)},
			{"rules.yaml", orDash(in.RulesSHA256)}, {"Model", orDash(strings.TrimSpace(in.Provider + " " + in.Model))},
			{"Model digest", orDash(in.ModelDigest)}, {"Prompt", orDash(in.PromptSHA256)}, {"TidySafe", orDash(in.TidysafeVersion)}}},
	}
}

// modeRow is one mode as INSTALL-MAC B5 explains it (C108).
type modeRow struct {
	Name, What, Access string
	Current            bool
}

func modeRows(current string) []modeRow {
	rows := []modeRow{
		{Name: config.ModeDryRun, What: "Nothing is moved or renamed; TidySafe shows what it would do.", Access: "read only"},
		{Name: config.ModeSupervised, What: "Every document waits for you with its proposed folder and name; it is filed only after you approve it.", Access: "write"},
		{Name: config.ModeLive, What: "Clear documents are filed at once; the others wait for you.", Access: "write"},
	}
	for i := range rows {
		rows[i].Current = rows[i].Name == current
	}
	return rows
}
