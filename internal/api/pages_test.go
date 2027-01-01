package api

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/configs"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/rules"
	"github.com/phsc84/tidysafe/internal/wire"
)

// Every event of the catalog has a text, and incomplete data does no harm.
func TestEventText(t *testing.T) {
	for _, e := range strings.Fields(`daemon_started daemon_stopped config_loaded config_rejected mode_changed run_started run_finished file_detected file_skipped
		file_deferred extraction_done classification decision mkdir action_intent action_result review_created review_resolved rule_proposed rule_created undo
		rules_edited archive_moved archive_removed archive_added archive_sync_done retry health attention_changed seen log_seen ingest_started ingest_stopped ingest_intent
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
	if b := get[wire.Rules](u, "/v1/rules"); len(b.Rows) != 0 {
		t.Error("empty state")
	}
	u.backend.view.Policy.Paths.RulesRepo = "/Users/tidysafe/rules"
	c, err := rules.Parse([]byte(testRules), map[string]bool{"rechnung": true, "steuern": true})
	if err != nil {
		t.Fatal(err)
	}
	u.backend.view.Rules = c.File.Rules
	u.exec(`INSERT INTO rule_hits(rule_id, hits, last_hit) VALUES ('r-0002', 12, '2026-12-07T08:00:00.000Z')`)
	u.event(50, "2026-12-07T08:00:00.000Z", "classification", fileA, `{"method":"rule","rule_id":"r-0002"}`)
	b := get[wire.Rules](u, "/v1/rules")
	const conditions = `text_head contains "Muster <b>" and (qr_iban equals "LI78 •••• 3456" or not filename matches "^x")`
	if b.Path != "/Users/tidysafe/rules/rules.yaml" || b.Refused != "" || !reflect.DeepEqual(b.Rows, []wire.RuleRow{
		{ID: "r-0002", Active: true, Order: 50, Category: "Rechnung", Sender: "Musterwerk", Conditions: conditions, Used: 12, LastUsed: "2026-12-07 09:00", Origin: "rv-000001",
			To: &wire.Target{Page: wire.PageWaiting, ID: "rv-000001"}},
		{ID: "r-0001", Order: 90, Category: "Steuerdokument", Sender: "Muster", Conditions: `text contains any of "Police", "Prämie"`, LastUsed: "never"}}) {
		t.Errorf("rules: %+v", b)
	}
	s := u.flat("/v1/rules/r-0002")
	for _, want := range []string{conditions, `Datum: (\S+) as 02.01.2006`, "Note Strom", "scan LI78 •••• 3456.pdf", "Used 12", "Active yes Order 50", "Created 2026-12-01 09:00"} {
		if !strings.Contains(s, want) {
			t.Errorf("rule lacks %q: %s", want, s)
		}
	}
	if !strings.Contains(u.flat("/v1/rules/r-0002?reveal=1"), "LI78 9999 9000 0001 2345 6") {
		t.Error("reveal=1 does not reveal")
	}

	// A refused rules.yaml is reported until something is loaded again; not in the settings.
	u.event(60, "2026-12-07T09:00:00.000Z", "config_rejected", "", `{"file":"rules.yaml","error":"duplicate <id>"}`)
	if b := get[wire.Rules](u, "/v1/rules"); b.Refused != "2026-12-07 10:00: duplicate <id>" {
		t.Errorf("refusal: %q", b.Refused)
	}
	if b := get[wire.Settings](u, "/v1/settings"); b.Refused != "" {
		t.Error("refused rules in the settings")
	}
	u.event(61, "2026-12-07T09:01:00.000Z", "config_loaded", "", `{}`)
	if b := get[wire.Rules](u, "/v1/rules"); b.Refused != "" {
		t.Error("old refusal shown")
	}
}

func TestSettings(t *testing.T) {
	u := newFileUI(t)
	l, err := config.Parse(configs.PolicyExample)
	if err != nil {
		t.Fatal(err)
	}
	v := &u.backend.view
	v.Policy, v.Fingerprint = l.Policy, strings.Repeat("f", 64)
	v.FingerprintOf = config.FingerprintInput{PolicySHA256: l.SHA256, Provider: "ollama", Model: "gemma4:12b", TidysafeVersion: "v-test"}
	b := get[wire.Settings](u, "/v1/settings")
	if b.Path != "/usr/local/etc/tidysafe/policy.yaml" || !b.Masked || len(b.Modes) != 3 || !b.Modes[0].Current || b.Modes[0].ID != "dry_run" || b.Modes[1].Current {
		t.Errorf("%+v", b)
	}
	s := u.flat("/v1/settings")
	for _, want := range []string{strings.Repeat("f", 64), l.SHA256, "Own accounts Privat: LI78 •••• 3456 Own client numbers", "File types pdf\njpeg\npng", "Archive /Volumes/Data/Archive",
		"10 steuern Steuerdokument Steuern/{year} {date}_{issuer}_{label} Steuerauszug", "ollama at http://127.0.0.1:11434", "Files on its own never",
		"Review items older than 168h", "Uploads Enabled yes", "every 15m Learns"} {
		if !strings.Contains(s, want) {
			t.Errorf("settings lack %q", want)
		}
	}
	for _, secret := range []string{"LI7899999", testToken, u.stored.PCTokens[0].SHA256} {
		if strings.Contains(s, secret) {
			t.Errorf("settings show %q", secret)
		}
	}
	if t.Failed() {
		t.Log(s)
	}
	if !strings.Contains(u.flat("/v1/settings?reveal=1"), "LI7899999000000123456") {
		t.Error("reveal=1 does not reveal")
	}
	// Why a changed policy was refused, as long as it is.
	u.event(60, "2026-12-07T09:00:00.000Z", "config_rejected", "", `{"file":"/etc/policy.yaml","error":"line 3: <x>"}`)
	if b := get[wire.Settings](u, "/v1/settings"); b.Refused != "" {
		t.Error("refusal shown although it is solved")
	}
	u.exec(`INSERT INTO attention(kind, severity, since, seq) VALUES ('config_rejected', 'critical', '2026-12-07T09:00:00.000Z', 60)`)
	if b := get[wire.Settings](u, "/v1/settings"); b.Refused != "2026-12-07 10:00: line 3: <x>" {
		t.Errorf("refusal: %q", b.Refused)
	}
}

// Every column of Rules and of Categories sorts (C139); equal rows stay in the order of evaluation.
func TestSortRulesAndCategories(t *testing.T) {
	u := newFileUI(t)
	const more = `  - id: r-0003
    enabled: true
    priority: 100
    match: { field: text, contains: Abo }
    set: { category: rechnung, issuer: anna }
    meta: { created_by: review }
`
	c, err := rules.Parse([]byte(testRules+more), map[string]bool{"rechnung": true, "steuern": true})
	if err != nil {
		t.Fatal(err)
	}
	u.backend.view.Rules = c.File.Rules
	u.exec(`INSERT INTO rule_hits(rule_id, hits, last_hit) VALUES ('r-0002', 2, '2026-12-07T08:00:00.000Z'), ('r-0003', 10, '2026-12-01T08:00:00.000Z')`)
	for q, want := range map[string]string{
		"":                        "order false: 2 1 3",
		"?sort=order&desc=1":      "order true: 3 1 2",
		"?sort=order&desc=0":      "order false: 2 1 3", // 100 after 90: numbers, not texts
		"?sort=id&desc=0":         "id false: 1 2 3",
		"?sort=active&desc=1":     "active true: 2 3 1",
		"?sort=category&desc=0":   "category false: 2 3 1",
		"?sort=category&desc=1":   "category true: 1 2 3",
		"?sort=sender&desc=0":     "sender false: 3 1 2", // whatever the case
		"?sort=conditions&desc=0": "conditions false: 3 1 2",
		"?sort=used&desc=1":       "used true: 3 2 1",
		"?sort=last_used&desc=1":  "last_used true: 2 3 1", // never last
		"?sort=origin&desc=1":     "origin true: 2 3 1",
	} {
		b := get[wire.Rules](u, "/v1/rules"+q)
		got := fmt.Sprintf("%s %v:", b.Sort, b.Desc)
		for _, r := range b.Rows {
			got += " " + strings.TrimPrefix(r.ID, "r-000")
		}
		if got != want {
			t.Errorf("rules%s: %q, want %q", q, got, want)
		}
	}

	l, err := config.Parse(configs.PolicyExample)
	if err != nil {
		t.Fatal(err)
	}
	u.backend.view.Policy = l.Policy
	value := map[string]func(wire.Category) string{
		"order": func(c wire.Category) string { return fmt.Sprintf("%09d", c.Order) }, "id": func(c wire.Category) string { return c.ID },
		"label": func(c wire.Category) string { return c.Label }, "folder": func(c wire.Category) string { return c.Folder },
		"file": func(c wire.Category) string { return c.File }, "signals": func(c wire.Category) string { return strings.Join(c.Signals, "\n") }}
	for key, of := range value {
		for _, desc := range []bool{false, true} {
			b := get[wire.Settings](u, "/v1/settings?sort="+key+"&desc="+map[bool]string{true: "1", false: "0"}[desc])
			if b.Sort != key || b.Desc != desc || len(b.Categories) != len(l.Policy.Categories) {
				t.Errorf("%s: %+v, %d categories", key, b.Sorted, len(b.Categories))
			}
			for i := 1; i < len(b.Categories); i++ {
				x, y := sortText(of(b.Categories[i-1])), sortText(of(b.Categories[i]))
				if !desc && x > y || desc && x < y {
					t.Errorf("%s, desc %v: %q before %q", key, desc, x, y)
				}
			}
		}
	}
	if b := get[wire.Settings](u, "/v1/settings"); b.Sort != "order" || b.Desc {
		t.Errorf("%+v", b.Sorted)
	}
	for _, bad := range []string{"/v1/rules?sort=x", "/v1/settings?sort=x"} {
		if w := u.v1("GET", bad, nil); w.Code != 422 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
}
