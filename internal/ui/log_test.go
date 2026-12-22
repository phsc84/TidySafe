package ui

import (
	"regexp"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/pipeline"
)

// Technical lists every event with its number, as the history did (C106).
func TestLogTechnical(t *testing.T) {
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
	const tech = "/log?view=technical"
	for path, want := range map[string]string{
		tech:                                    "43 42 41 40 31 2 1",
		tech + "&event=all":                     "43 42 41 40 31 2 1",
		tech + "&from=2026-12-06&to=2026-12-06": "42 41",
		tech + "&to=2026-12-05":                 "40",
		tech + "&event=action_result":           "42 41",
		tech + "&event=file_deferred":           "",
		tech + "&file=" + fileE:                 "31",
		tech + "&file=CCCCCCCC":                 "41",
		tech + "&file=anna_":                    "41", // a part of name or folder; _ is no wildcard
		tech + "&file=n_a":                      "",
		tech + "&page=99":                       "43 42 41 40 31 2 1",
		tech + "&event=x%27+OR+1&page=-1&to=":   "422",
		tech + "&from=6.12.2026":                "422",
		tech + "&to=2026-13-01":                 "422",
	} {
		if want == "422" {
			if w := u.page(path); w.Code != 422 || !strings.Contains(w.Body.String(), `role="alert"`) || strings.Contains(w.Body.String(), "<tbody>") {
				t.Errorf("%s: %d", path, w.Code)
			}
			continue
		}
		if got := rows(path); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}

	w := u.page(tech + "&event=action_result")
	body, plain := w.Body.String(), text(w)
	for _, want := range []string{"41 2026-12-06 00:00:00 action_result daemon alt.pdf filed → Privat/LI78 •••• 3456.pdf", "not moved: failed (blocked)", "&lt;i&gt;brief&lt;/i&gt;.pdf", "2 events"} {
		if !strings.Contains(plain, want) {
			t.Errorf("technical log lacks %q", want)
		}
	}
	for _, want := range []string{`<a href="/documents/` + fileC + `">`, `<option value="action_result" selected>`, `data-shortcut="/"`, `name="view" value="technical"`,
		`<a class="chip" href="/log?view=technical" aria-current="page">Technical</a>`} {
		if !strings.Contains(body, want) {
			t.Errorf("technical log lacks %s", want)
		}
	}
	if strings.Contains(body, "9000 0001") || strings.Contains(body, "<i>") || strings.Contains(body, "style=") {
		t.Error("IBAN, markup or inline style")
	}
	if t.Failed() {
		t.Log(plain)
	}

	for i := 100; i < 200; i++ {
		u.event(i, "2026-12-07T08:00:00.000Z", "health", "", `{"component":"llm","ok":true}`)
	}
	first, last := u.page(tech+"&event=health&from=2026-12-01").Body.String(), u.page(tech+"&event=health&page=2").Body.String()
	if !strings.Contains(first, `href="/log?event=health&amp;from=2026-12-01&amp;page=2&amp;view=technical"`) || !strings.Contains(first, "Page 1/2 · 100 events") ||
		!strings.Contains(last, `href="/log?event=health&amp;view=technical">‹ Prev`) || strings.Contains(last, "Next ›") {
		t.Error("pager")
	}
	u.backend.db = nil
	if w := u.page(tech); w.Code != 503 {
		t.Errorf("without an index: %d", w.Code)
	}
}

// The overview lists what is not about one document, by category, with health on top (C106).
func TestLog(t *testing.T) {
	u := newFileUI(t)
	conf := func(policy, rules string) string {
		return `{"policy_sha256":"` + policy + `","rules_sha256":"` + rules + `","trigger":"start"}`
	}
	u.event(50, "2026-12-07T06:00:00.000Z", "daemon_started", "", `{"tidysafe_version":"36ccb77"}`)
	u.event(51, "2026-12-07T06:00:01.000Z", "config_loaded", "", conf("p1", "r1"))
	u.event(52, "2026-12-07T07:00:00.000Z", "config_loaded", "", conf("p1", "r1")) // nothing changed: not listed
	u.event(53, "2026-12-07T07:30:00.000Z", "config_loaded", "", conf("p1", "r2"))
	u.event(54, "2026-12-07T08:00:00.000Z", "health", "", `{"component":"archive","ok":false,"detail":"missing"}`)
	u.event(55, "2026-12-07T08:01:00.000Z", "error", fileC, `{"component":"executor","code":"io"}`) // about a document: not listed
	u.event(56, "2026-12-07T08:02:00.000Z", "error", "", `{"component":"llm","code":"timeout"}`)
	u.event(57, "2026-12-07T08:03:00.000Z", "mode_changed", "", `{"from":"dry_run","to":"supervised"}`)
	u.event(58, "2026-12-07T08:04:00.000Z", "ingest_started", "", `{}`)
	u.event(59, "2026-12-07T08:05:00.000Z", "rule_created", "", `{"rule_id":"r-0008"}`)
	u.event(60, "2026-12-07T08:06:00.000Z", "halted", "", `{"reason":"journal","detail":"x"}`)
	u.event(61, "2026-12-07T08:07:00.000Z", "run_finished", "", `{"duration_ms":6400,"counts":{"filed":2}}`)
	v := &u.backend.view
	v.ModelDigest, v.DiskFreeMB = "sha256:0123456789abcdef0123", 812*1024
	v.Health = map[string]pipeline.ComponentHealth{"llm": {Known: true, Detail: "timeout"}, "disk": {Known: true, OK: true}}
	u.meta("last_seq", "61")

	cats := func(path string) string { // the categories listed, in order
		t.Helper()
		w := u.page(path)
		if w.Code != 200 {
			t.Errorf("%s: %d", path, w.Code)
		}
		var out []string
		for _, m := range regexp.MustCompile(`<td class="muted">[^<]*</td><td>(\w+)</td>`).FindAllStringSubmatch(w.Body.String(), -1) {
			out = append(out, m[1])
		}
		return strings.Join(out, " ")
	}
	for path, want := range map[string]string{
		"/log":                           "Safety Rules Uploads Settings System Health Settings Settings System",
		"/log?sort=time&dir=asc":         "System Settings Settings Health System Settings Uploads Rules Safety",
		"/log?sort=category":             "Health Rules Safety Settings Settings Settings System System Uploads",
		"/log?sort=category&dir=desc":    "Uploads System System Settings Settings Settings Safety Rules Health",
		"/log?category=settings":         "Settings Settings Settings",
		"/log?category=system&q=TIMEOUT": "System",
		"/log?q=archive":                 "Health",
		"/log?from=2026-12-08":           "",
	} {
		if got := cats(path); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
	w := u.page("/log")
	body, plain := w.Body.String(), text(w)
	for _, want := range []string{"Health now Language model Problem timeout Archive Not checked yet Disk OK 812 GB free Journal OK seq 61",
		"Last check of the inbox", "6.4 s · 2 filed", "TidySafe 36ccb77 started", "Mode dry_run → supervised", "Archive has a problem (missing)",
		"Rule r-0008 created", "Upload agent started", "Stopped: journal (x)", "Page 1/1 · 9 entries"} {
		if !strings.Contains(plain, want) {
			t.Errorf("log lacks %q", want)
		}
	}
	for _, no := range []string{"run finished", "filed →", "executor"} {
		if strings.Contains(plain, no) {
			t.Errorf("log shows %q", no)
		}
	}
	for _, want := range []string{`<th class="w-time" aria-sort="descending"><a class="sort" href="/log?dir=asc&amp;sort=time">Time <span aria-hidden="true">▼</span></a></th>`,
		`<a class="sort" href="/log?dir=asc&amp;sort=category">Category</a>`, `<a class="chip" href="/log" aria-current="page">Overview</a>`} {
		if !strings.Contains(body, want) {
			t.Errorf("log lacks %s", want)
		}
	}
	if t.Failed() {
		t.Log(plain)
	}
	// The filters stay when sorting.
	if b := u.page("/log?category=settings").Body.String(); !strings.Contains(b, `href="/log?category=settings&amp;dir=asc&amp;sort=category"`) {
		t.Error("sorting drops the filter")
	}
	for _, bad := range []string{"category=x", "sort=x", "dir=up", "from=7.12.2026"} {
		if w := u.page("/log?" + bad); w.Code != 422 || !strings.Contains(w.Body.String(), `role="alert"`) || strings.Contains(w.Body.String(), "<tbody>") {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	if w := u.page("/history"); w.Code != 404 {
		t.Errorf("/history: %d (C110)", w.Code)
	}
}
