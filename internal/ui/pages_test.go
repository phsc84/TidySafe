package ui

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/configs"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/rules"
)

// Every event of the catalog has a text, and incomplete data does no harm.
func TestEventText(t *testing.T) {
	for _, e := range strings.Fields(`daemon_started daemon_stopped config_loaded config_rejected mode_changed run_started run_finished file_detected file_skipped
		file_deferred extraction_done classification decision mkdir action_intent action_result review_created review_resolved rule_proposed rule_created undo
		rules_edited archive_moved archive_removed archive_added archive_sync_done retry health attention_changed seen ingest_started ingest_stopped ingest_intent
		ingest_result ingest_deferred kill_switch halted resumed journal_repaired error`) {
		if eventText(e, map[string]any{"method": "rule", "status": "failed", "action": "unfile"}) == "" || len(eventText(e, nil)) > 200 {
			t.Errorf("%s: no text", e)
		}
	}
	if eventText("something_new", nil) != "" {
		t.Error("unknown event")
	}
}

const testRules = `version: 1
rules:
  - id: r-0002
    enabled: true
    priority: 50
    match: { all: [ { field: text_head, contains: "Muster <b>" }, { any: [ { field: qr_iban, equals: "LI78 9999 9000 0001 2345 6" }, { not: { field: filename, regex: "^x" } } ] } ] }
    set: { category: rechnung, issuer: Musterwerk }
    date: { regex: 'Datum: (\S+)', format: "02.01.2006" }
    meta: { created_at: "2026-12-01T08:00:00Z", created_by: review, origin: rv-000001, note: "Strom" }
  - id: r-0001
    enabled: false
    priority: 90
    match: { field: text, contains_any: [Police, Prämie] }
    set: { category: steuern, issuer: Muster }
`

func TestRules(t *testing.T) {
	u := newFileUI(t)
	if b := u.page("/rules").Body.String(); !strings.Contains(b, "There are no rules") {
		t.Error("empty state")
	}
	c, err := rules.Parse([]byte(testRules), map[string]bool{"rechnung": true, "steuern": true})
	if err != nil {
		t.Fatal(err)
	}
	u.backend.view.Rules = c.File.Rules
	u.exec(`INSERT INTO rule_hits(rule_id, hits, last_hit) VALUES ('r-0002', 12, '2026-12-07T08:00:00.000Z')`)
	u.event(50, "2026-12-07T08:00:00.000Z", "classification", fileA, `{"method":"rule","rule_id":"r-0002"}`)
	w := u.page("/rules")
	plain := text(w)
	const conditions = `text_head contains &#34;Muster &lt;b&gt;&#34; and (qr_iban equals &#34;LI78 •••• 3456&#34; or not filename matches &#34;^x&#34;)`
	for _, want := range []string{"r-0002 yes 50 Rechnung Musterwerk " + conditions + " 12 2026-12-07 09:00 rv-000001 r-0001 no 90 Steuerdokument Muster",
		`text contains any of &#34;Police&#34;, &#34;Prämie&#34; 0 never —`} {
		if w.Code != 200 || !strings.Contains(plain, want) {
			t.Errorf("rules lack %q (%d)", want, w.Code)
		}
	}
	if b := w.Body.String(); strings.Contains(b, "9000 0001") || strings.Contains(b, "refused") || !strings.Contains(b, `<a href="/waiting/rv-000001">`) {
		t.Error("IBAN, refusal or origin")
	}
	w = u.page("/rules/r-0002")
	plain = text(w)
	for _, want := range []string{"Rules › r-0002", conditions, `Datum: (\S&#43;) as 02.01.2006`, "Note Strom", "scan LI78 •••• 3456.pdf", "Used 12", "Active yes Order 50", "Created 2026-12-01 09:00"} {
		if !strings.Contains(plain, want) {
			t.Errorf("rule lacks %q", want)
		}
	}
	if t.Failed() {
		t.Log(plain)
	}
	if !strings.Contains(u.page("/rules/r-0002?reveal=1").Body.String(), "LI78 9999 9000 0001 2345 6") {
		t.Error("reveal=1 does not reveal")
	}
	if w := u.page("/rules/r-9999"); w.Code != 404 {
		t.Errorf("unknown rule: %d", w.Code)
	}

	// A refused rules.yaml is reported until something is loaded again; not on the config page.
	u.event(60, "2026-12-07T09:00:00.000Z", "config_rejected", "", `{"file":"rules.yaml","error":"duplicate <id>"}`)
	if b := u.page("/rules").Body.String(); !strings.Contains(b, "2026-12-07 10:00: duplicate &lt;id&gt;") {
		t.Error("refusal not shown")
	}
	if strings.Contains(u.page("/settings").Body.String(), "refused") {
		t.Error("refused rules on the config page")
	}
	u.event(61, "2026-12-07T09:01:00.000Z", "config_loaded", "", `{}`)
	if strings.Contains(u.page("/rules").Body.String(), "refused") {
		t.Error("old refusal shown")
	}
}

func TestConfigPage(t *testing.T) {
	u := newFileUI(t)
	l, err := config.Parse(configs.PolicyExample)
	if err != nil {
		t.Fatal(err)
	}
	v := &u.backend.view
	v.Policy, v.Fingerprint = l.Policy, strings.Repeat("f", 64)
	v.FingerprintOf = config.FingerprintInput{PolicySHA256: l.SHA256, Provider: "ollama", Model: "gemma4:12b", TidysafeVersion: "v-test"}
	u.stored.APITokenBcrypt = "secret-hash"
	w := u.page("/settings")
	body, plain := w.Body.String(), text(w)
	for _, want := range []string{strings.Repeat("f", 64), l.SHA256, "dry_run (in force) Nothing is moved", "Own accounts Privat: LI78 •••• 3456 Own client numbers", "File types pdf jpeg", "Archive /Volumes/Data/Archive", "Own accounts Privat: LI78 •••• 3456",
		"10 steuern Steuerdokument Steuern/{year} {date}_{issuer}_{label} Steuerauszug", "ollama at http://127.0.0.1:11434", "Files on its own never",
		"Review items older than 168h Uploads", "Uploads Enabled yes", "every 15m Learns"} {
		if w.Code != 200 || !strings.Contains(plain, want) {
			t.Errorf("config lacks %q (%d)", want, w.Code)
		}
	}
	if !strings.Contains(body, "<dd>pdf\njpeg\npng") || !strings.Contains(body, `section class="card panel wide" aria-labelledby="h-reading"`) || !strings.Contains(body, `id="mode"`) {
		t.Error("lists one per line, wide sections, mode section (C108, C109)")
	}
	for _, secret := range []string{"LI7899999", "secret-hash", u.stored.UIPasswordBcrypt, "style=", "refused"} {
		if strings.Contains(body, secret) {
			t.Errorf("config shows %q", secret)
		}
	}
	if t.Failed() {
		t.Log(plain)
	}
	if !strings.Contains(u.page("/settings?reveal=1").Body.String(), "LI7899999000000123456") {
		t.Error("reveal=1 does not reveal")
	}
	// Why a changed policy was refused, as long as it is.
	u.event(60, "2026-12-07T09:00:00.000Z", "config_rejected", "", `{"file":"/etc/policy.yaml","error":"line 3: <x>"}`)
	if strings.Contains(u.page("/settings").Body.String(), "line 3") {
		t.Error("refusal shown although it is solved")
	}
	u.exec(`INSERT INTO attention(kind, severity, since, seq) VALUES ('config_rejected', 'critical', '2026-12-07T09:00:00.000Z', 60)`)
	if !strings.Contains(u.page("/settings").Body.String(), fmt.Sprintf("%s: line 3: &lt;x&gt;", "2026-12-07 10:00")) {
		t.Error("refusal not shown")
	}
}

// Rules and Settings say where their file is and have a button that opens it through the PC app (C49,
// C113, C132): a fixed link without data. The pages change nothing themselves.
func TestEditButtons(t *testing.T) {
	u := newReviewUI(t)
	p := u.backend.view.Policy
	p.Paths.RulesRepo = "/Users/tidysafe/rules"
	for page, want := range map[string][]string{
		"/settings": {">/usr/local/etc/tidysafe/policy.yaml<", `href="tidysafe-edit-settings:">Edit settings…<`},
		"/rules":    {">/Users/tidysafe/rules/rules.yaml<", `href="tidysafe-edit-rules:">Edit rules…<`},
	} {
		b := u.page(page).Body.String()
		for _, w := range want {
			if !strings.Contains(b, w) {
				t.Errorf("%s lacks %s", page, w)
			}
		}
		if strings.Contains(b, "<form") || strings.Contains(b, "vim ") {
			t.Errorf("%s has a form or names vim", page)
		}
	}
	if w := u.page("/rules/edit"); w.Code != 404 { // the editor of C107 is gone
		t.Errorf("/rules/edit: %d", w.Code)
	}
	if w := u.submit("/rules/edit", url.Values{"action": {"save"}, "text": {"version: 1\nrules: []\n"}}); w.Code != 404 && w.Code != 405 {
		t.Errorf("POST /rules/edit: %d", w.Code)
	}
}
