package ui

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/configs"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/rules"
)

func TestHistory(t *testing.T) {
	u := newFileUI(t)
	u.event(40, "2026-12-05T22:59:59.000Z", "run_started", "", `{"trigger":"timer"}`) // 23:59:59 on the 5th in Zurich
	u.event(41, "2026-12-05T23:00:00.000Z", "action_result", fileC, `{"op":"resolve","status":"ok","dst":{"root":"archive_root","path":"Privat/LI78 9999 9000 0001 2345 6.pdf"}}`)
	u.event(42, "2026-12-06T22:59:59.000Z", "action_result", fileB, `{"op":"to_review","status":"failed","error":{"code":"blocked"}}`)
	u.event(43, "2026-12-06T23:00:00.000Z", "mode_changed", "", `{"from":"dry_run","to":"live"}`)
	rows := func(path string) string { // the seqs shown
		t.Helper()
		w := u.page(path)
		if w.Code != 200 {
			t.Errorf("%s: %d", path, w.Code)
		}
		var out []string
		for _, m := range regexp.MustCompile(`<td class="num muted">(\d+)</td>`).FindAllStringSubmatch(w.Body.String(), -1) {
			out = append(out, m[1])
		}
		return strings.Join(out, " ")
	}
	for path, want := range map[string]string{
		"/history?event=all": "43 42 41 40 31 2 1",
		"/history?event=all&from=2026-12-06&to=2026-12-06": "42 41",
		"/history?event=all&to=2026-12-05":                 "40",
		"/history?event=action_result":                     "42 41",
		"/history?event=file_deferred":                     "",
		"/history?event=all&method=user":                   "41",
		"/history?method=archive&event=action_result":      "42",
		"/history?event=all&file=" + fileE:                 "31",
		"/history?event=all&file=CCCCCCCC":                 "41",
		"/history?event=all&file=anna_":                    "41", // a part of name or folder; _ is no wildcard
		"/history?event=all&file=n_a":                      "",
		"/history?event=all&page=99":                       "43 42 41 40 31 2 1",
		"/history?event=x%27+OR+1&unknown=1&page=-1&to=":   "422",
	} {
		if want == "422" {
			if w := u.page(path); w.Code != 422 {
				t.Errorf("%s: %d", path, w.Code)
			}
			continue
		}
		if got := rows(path); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
	u.exec(`UPDATE files SET method = 'llm_auto' WHERE file_id = ?`, fileC)
	if got := rows("/history?event=all&method=llm"); got != "41" {
		t.Errorf("llm: %s", got)
	}
	for _, bad := range []string{"from=6.12.2026", "to=2026-13-01", "method=x"} {
		w := u.page("/history?" + bad)
		if b := w.Body.String(); w.Code != 422 || !strings.Contains(b, `role="alert"`) || strings.Contains(b, "<tbody>") {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}

	w := u.page("/history?event=action_result")
	body, plain := w.Body.String(), text(w)
	for _, want := range []string{"41 2026-12-06 00:00:00 action_result daemon alt.pdf filed → Privat/LI78 •••• 3456.pdf", "not moved: failed (blocked)", "&lt;i&gt;brief&lt;/i&gt;.pdf", "2 events"} {
		if !strings.Contains(plain, want) {
			t.Errorf("history lacks %q", want)
		}
	}
	for _, want := range []string{`<a href="/documents/` + fileC + `">`, `<option value="action_result" selected>`, `data-shortcut="/"`, "/static/app."} {
		if !strings.Contains(body, want) {
			t.Errorf("history lacks %s", want)
		}
	}
	if strings.Contains(body, "9000 0001") || strings.Contains(body, "<i>") || strings.Contains(body, "style=") {
		t.Error("IBAN, markup or inline style")
	}
	if t.Failed() {
		t.Log(plain)
	}

	// For people: without technical events, the first reading of the archive, and internal words.
	u.event(44, "2026-12-06T23:01:00.000Z", "archive_added", fileD, `{"trigger":"index_archive","to":{"root":"archive_root","path":"Bank/neu.pdf"}}`)
	plain = text(u.page("/history"))
	for _, want := range []string{"7 Dec 2026, 00:00 mode dry_run → live TidySafe", "6 Dec 2026, 00:00 alt.pdf filed → Privat/LI78 •••• 3456.pdf TidySafe",
		"x.pdf you added Rechnungen/2025/Strom", "4 events"} {
		if !strings.Contains(plain, want) {
			t.Errorf("history for people lacks %q: %s", want, plain)
		}
	}
	for _, no := range []string{"run started", "Bank/neu.pdf", "action_result"} {
		if strings.Contains(plain, no) {
			t.Errorf("history for people shows %q", no)
		}
	}
	if s := text(u.page("/history?file=NEU.pd")); !strings.Contains(s, "found in the archive: Bank/neu.pdf") || !strings.Contains(s, "Bank/neu.pdf TidySafe Page 1/1 · 1 event") {
		t.Errorf("a search finds every document: %s", s)
	}

	for i := 100; i < 200; i++ {
		u.event(i, "2026-12-07T08:00:00.000Z", "health", "", `{"component":"llm","ok":true}`)
	}
	first, last := u.page("/history?event=health&from=2026-12-01").Body.String(), u.page("/history?event=health&page=2").Body.String()
	if !strings.Contains(first, `href="/history?event=health&amp;from=2026-12-01&amp;page=2"`) || !strings.Contains(first, "Page 1/2 · 100 events") ||
		!strings.Contains(last, `href="/history?event=health">‹ Prev`) || strings.Contains(last, "Next ›") {
		t.Error("pager")
	}
	u.backend.db = nil
	if w := u.page("/history"); w.Code != 503 {
		t.Errorf("without an index: %d", w.Code)
	}
}

// Every event of the catalog has a text, and incomplete data does no harm.
func TestEventText(t *testing.T) {
	for _, e := range strings.Fields(`daemon_started daemon_stopped config_loaded config_rejected mode_changed run_started run_finished file_detected file_skipped
		file_deferred extraction_done classification decision mkdir action_intent action_result review_created review_resolved rule_proposed rule_created undo
		archive_moved archive_removed archive_added archive_sync_done retry health attention_changed seen ingest_started ingest_stopped ingest_intent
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
	for _, want := range []string{"r-0002 yes 50 Rechnung Musterwerk " + conditions + " 12 Mon 7 Dec 09:00 rv-000001 r-0001 no 90 Steuerdokument Muster",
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
	for _, want := range []string{"Rules › r-0002", conditions, `Datum: (\S&#43;) as 02.01.2006`, "Note Strom", "scan LI78 •••• 3456.pdf", "Hits 12"} {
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
	if b := u.page("/rules").Body.String(); !strings.Contains(b, "Mon 7 Dec 10:00: duplicate &lt;id&gt;") {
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
	for _, want := range []string{strings.Repeat("f", 64), l.SHA256, "Mode dry_run", "Archive /Volumes/Data/Archive", "Own accounts Privat: LI78 •••• 3456",
		"10 steuern Steuerdokument Steuern/{year} {date}_{issuer}_{label} Steuerauszug", "ollama at http://127.0.0.1:11434", "Files on its own never",
		"Review items older than 168h Uploads", "Uploads Enabled yes", "every 15m Learns"} {
		if w.Code != 200 || !strings.Contains(plain, want) {
			t.Errorf("config lacks %q (%d)", want, w.Code)
		}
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
	if !strings.Contains(u.page("/settings").Body.String(), fmt.Sprintf("%s: line 3: &lt;x&gt;", "Mon 7 Dec 10:00")) {
		t.Error("refusal not shown")
	}
}

// Rules and Config say where their file is and how to edit it (C49); the pages change nothing.
func TestEditHints(t *testing.T) {
	u := newReviewUI(t)
	p := u.backend.view.Policy
	p.Paths.RulesRepo = "/Users/tidysafe/rules"
	p.UI.SSHHost = "tidysafe-admin"
	for page, want := range map[string][]string{
		"/settings": {"/usr/local/etc/tidysafe/policy.yaml", `ssh -t tidysafe-admin &#34;LANG=en_US.UTF-8 vim /usr/local/etc/tidysafe/policy.yaml&#34;`},
		"/rules":    {"/Users/tidysafe/rules/rules.yaml", `ssh -t tidysafe-admin &#34;cd / &amp;&amp; sudo -H -u tidysafe env LANG=en_US.UTF-8 vim /Users/tidysafe/rules/rules.yaml&#34;`},
	} {
		b := u.page(page).Body.String()
		for _, w := range want {
			if !strings.Contains(b, ">"+w+"<") {
				t.Errorf("%s lacks %s", page, w)
			}
		}
		if strings.Contains(b, "<form") {
			t.Errorf("%s has a form", page)
		}
	}
	p.UI.SSHHost = ""
	if got := newEditHint(p, "/a b/it's.yaml", "", "").Command; got != `LANG=en_US.UTF-8 vim '/a b/it'\''s.yaml'` {
		t.Error(got)
	}
}
