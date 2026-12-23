package api

import (
	"strconv"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/wire"
)

// Technical lists every event with its number (C106).
func TestTechnical(t *testing.T) {
	u := newFileUI(t)
	u.event(40, "2026-12-05T22:59:59.000Z", "run_started", "", `{"trigger":"timer"}`) // 23:59:59 on the 5th in Zurich
	u.event(41, "2026-12-05T23:00:00.000Z", "action_result", fileC, `{"op":"resolve","status":"ok","dst":{"root":"archive_root","path":"Privat/LI78 9999 9000 0001 2345 6.pdf"}}`)
	u.event(42, "2026-12-06T22:59:59.000Z", "action_result", fileB, `{"op":"to_review","status":"failed","error":{"code":"blocked"}}`)
	u.event(43, "2026-12-06T23:00:00.000Z", "mode_changed", "", `{"from":"dry_run","to":"live"}`)
	const tech = "/v1/log/technical"
	for q, want := range map[string]string{
		"":                               "43 42 41 40 31 2 1",
		"?event=all":                     "43 42 41 40 31 2 1",
		"?from=2026-12-06&to=2026-12-06": "42 41",
		"?to=2026-12-05":                 "40",
		"?event=action_result":           "42 41",
		"?event=file_deferred":           "",
		"?file=" + fileE:                 "31",
		"?file=CCCCCCCC":                 "41",
		"?file=anna_":                    "41", // a part of name or folder; _ is no wildcard
		"?file=n_a":                      "",
		"?page=99":                       "43 42 41 40 31 2 1",
		"?event=x%27+OR+1&page=-1&to=":   "problem",
		"?from=6.12.2026":                "problem",
		"?to=2026-13-01":                 "problem",
	} {
		b := get[wire.Technical](u, tech+q)
		var got []string
		for _, r := range b.Rows {
			got = append(got, strconv.FormatInt(r.Seq, 10))
		}
		if b.Problem != "" {
			got = append(got, "problem")
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s: %v, want %s", q, got, want)
		}
	}
	b := get[wire.Technical](u, tech+"?event=action_result")
	if r := b.Rows[1]; r.Time != "2026-12-06 00:00:00" || r.Name != "alt.pdf" || r.Text != "filed → Privat/LI78 •••• 3456.pdf" || r.FileID != fileC || r.Data != "" ||
		b.Rows[0].Text != "not moved: failed (blocked)" || b.Rows[0].Name != "<i>brief</i>.pdf" || b.At.Total != 2 {
		t.Errorf("%+v", b)
	}
	for i := 100; i < 200; i++ {
		u.event(i, "2026-12-07T08:00:00.000Z", "health", "", `{"component":"llm","ok":true}`)
	}
	if b := get[wire.Technical](u, tech+"?event=health&page=2"); b.At != (wire.Pages{Page: 2, Pages: 2, Total: 100}) || len(b.Rows) != 50 {
		t.Errorf("second page: %+v", b.At)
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
	for q, want := range map[string]string{
		"":                           "Safety Rules Uploads Settings System Health Settings Settings System",
		"?sort=time&desc=0":          "System Settings Settings Health System Settings Uploads Rules Safety",
		"?sort=category&desc=0":      "Health Rules Safety Settings Settings Settings System System Uploads",
		"?sort=category&desc=1":      "Uploads System System Settings Settings Settings Safety Rules Health",
		"?category=settings":         "Settings Settings Settings",
		"?category=system&q=TIMEOUT": "System",
		"?q=archive":                 "Health",
		"?from=2026-12-08":           "",
	} {
		var got []string
		for _, r := range get[wire.Log](u, "/v1/log"+q).Rows {
			got = append(got, r.Category)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s: %v, want %s", q, got, want)
		}
	}
	s := u.flat("/v1/log")
	for _, want := range []string{"Language model Problem · timeout critical Archive Not checked yet Disk OK · 812 GB free ok Journal OK · seq 61", "6.4 s · 2 filed",
		"TidySafe 36ccb77 started", "Mode dry_run → supervised", "Archive has a problem (missing)", "Rule r-0008 created", "Upload agent started", "Stopped: journal (x)"} {
		if !strings.Contains(s, want) {
			t.Errorf("log lacks %q: %s", want, s)
		}
	}
	for _, no := range []string{"run finished", "filed →", "executor"} {
		if strings.Contains(s, no) {
			t.Errorf("log shows %q", no)
		}
	}
	for _, bad := range []string{"category=x", "sort=x", "from=7.12.2026"} {
		if b := get[wire.Log](u, "/v1/log?"+bad); b.Problem == "" || len(b.Rows) != 0 {
			t.Errorf("%s: %+v", bad, b)
		}
	}
}
