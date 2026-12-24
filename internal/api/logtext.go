package api

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/pipeline"
)

// The words for an event in the log (§18.6.6).

// eventData reads the (masked) data of §15.5; what is missing is "".
type eventData map[string]any

func (d eventData) str(k string) string {
	switch t := d[k].(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	}
	return ""
}

// list is a list of texts.
func (d eventData) list(k string) []string {
	l, _ := d[k].([]any)
	var out []string
	for _, v := range l {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// place is a Loc; the archive is left out, because it is the usual one.
func (d eventData) place(k string) string {
	l, _ := d[k].(map[string]any)
	root, _ := l["root"].(string)
	p, _ := l["path"].(string)
	if root == "archive_root" || root == "" {
		return p
	}
	return root + "/" + p
}

// values are category, issuer and date as far as they are set.
func (d eventData) values() string {
	var parts []string
	for _, k := range []string{"category", "issuer", "date"} {
		if t := d.str(k); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " · ")
}

func paren(s string) string {
	if s == "" {
		return ""
	}
	return " (" + s + ")"
}

func arrow(s string) string {
	if s == "" {
		return ""
	}
	return " → " + s
}

// eventText says in a few words what happened.
func eventText(event string, data map[string]any) string {
	d := eventData(data)
	switch event {
	case "daemon_started":
		return "TidySafe " + d.str("tidysafe_version") + " started"
	case "daemon_stopped":
		return "TidySafe stopped" + paren(d.str("signal"))
	case "config_loaded":
		return "configuration loaded" + paren(d.str("trigger"))
	case "config_rejected":
		return "configuration refused, the previous one stays active"
	case "mode_changed":
		return "mode " + d.str("from") + arrow(d.str("to"))
	case "run_started":
		return "run started" + paren(d.str("trigger"))
	case "run_finished":
		var c pipeline.RunCounts
		raw, _ := json.Marshal(d["counts"])
		json.Unmarshal(raw, &c)
		return "run finished: " + runText(c)
	case "file_detected":
		return "new file " + d.str("original_name")
	case "file_skipped":
		return d.str("original_name") + " skipped" + paren(d.str("reason"))
	case "file_deferred":
		return d.str("original_name") + " waits" + paren(d.str("reason"))
	case "extraction_done":
		if d["rekey"] == true {
			return "sender key computed again"
		}
		t := "text read, " + d.str("page_count") + " pages"
		if d.str("page_count") == "1" {
			t = "text read, 1 page"
		}
		if d["ocr_used"] == true {
			t += ", by OCR"
		}
		return t
	case "classification":
		if d["archive_signal_conflict"] == true {
			return "looks like another category than the earlier documents of this sender"
		}
		how := methodNames[d.str("method")]
		if id := d.str("rule_id"); id != "" {
			how = "rule " + id
		}
		return d.values() + paren(how)
	case "decision":
		if d.str("mode") == config.ModeDryRun {
			switch d.str("decision") {
			case "file":
				return "would be filed"
			case "review":
				return "would need you" + paren(shortReason(d.str("reason")))
			}
		}
		return "decided: " + d.str("decision") + paren(d.str("reason"))
	case "mkdir":
		return "folder created: " + d.place("dir")
	case "action_intent":
		if d.str("op") == "purge" {
			return "about to remove " + d.place("src")
		}
		return "about to move" + arrow(d.place("dst"))
	case "action_result":
		switch st := d.str("status"); st {
		case "ok", "recovered_ok", "dry_run":
			switch op := d.str("op"); op {
			case "to_review", "delete", "return", "restore", "purge": // its place there says nothing
				return actionText(op, st)
			}
			return actionText(d.str("op"), st) + arrow(d.place("dst"))
		default:
			e, _ := d["error"].(map[string]any)
			return "not moved: " + st + paren(eventData(e).str("code"))
		}
	case "review_created":
		return "in review as " + d.str("review_id") + paren(d.str("reason"))
	case "review_resolved":
		t := map[string]string{"approve": "approved", "file": "filed by you", "unfile": "left unfiled", "reopen": "opened again",
			"vanished": "the file is no longer in review"}[d.str("action")]
		v, _ := d["values"].(map[string]any)
		if s := eventData(v).values(); s != "" {
			t += ": " + s
		}
		return t + paren(d.str("review_id"))
	case "undo":
		return "back to review as " + d.str("review_id")
	case "rule_proposed":
		return "rule drafted" + paren(d.str("review_id"))
	case "rule_created":
		return "rule " + d.str("rule_id") + " created"
	case "rules_edited":
		var parts []string
		for _, k := range [][2]string{{"added", "added"}, {"changed", "changed"}, {"removed", "removed"}} {
			if ids := d.list(k[0]); len(ids) > 0 {
				parts = append(parts, strings.Join(ids, ", ")+" "+k[1])
			}
		}
		t := "rules.yaml edited"
		if len(parts) > 0 {
			t += ": " + strings.Join(parts, "; ")
		}
		if c := d.str("commit"); c != "" {
			t += " (commit " + c[:min(len(c), 7)] + ")"
		}
		return t
	case "archive_moved":
		from := d.place("from")
		if from == "" {
			from = "it"
		}
		return "you moved " + from + arrow(d.place("to"))
	case "archive_removed":
		return "you deleted " + orDash(d.place("from"))
	case "archive_added":
		if d.str("trigger") == pipeline.TriggerIndexArchive {
			return "found in the archive: " + d.place("to")
		}
		return "you added " + d.place("to")
	case "archive_sync_done":
		return fmt.Sprintf("archive compared: %s moved, %s deleted, %s added", d.str("moved"), d.str("removed"), d.str("added"))
	case "retry":
		return "tried again"
	case "health":
		if d["ok"] == true {
			return componentName(d.str("component")) + " works"
		}
		return componentName(d.str("component")) + " has a problem" + paren(d.str("detail"))
	case "attention_changed":
		t := attentionTexts[d.str("kind")][0]
		if t == "" {
			t = d.str("kind")
		}
		if d["active"] == true {
			return t + paren(d.str("detail"))
		}
		return "solved: " + t
	case "seen":
		return "seen up to seq " + d.str("to_seq")
	case "kill_switch":
		if d["present"] == true {
			return "kill switch on"
		}
		return "kill switch off"
	case "halted":
		return "stopped: " + d.str("reason") + paren(d.str("detail"))
	case "resumed":
		return "resumed"
	case "journal_repaired":
		return "incomplete last line of the journal removed"
	case "error":
		return componentName(d.str("component")) + ": " + d.str("code") + paren(d.str("message"))
	case "ingest_started":
		return "upload agent started"
	case "ingest_stopped":
		return "upload agent stopped" + paren(d.str("reason"))
	case "ingest_intent", "ingest_deferred":
		return "upload " + d.str("src_name") + paren(d.str("reason"))
	case "ingest_result":
		return "upload " + d.str("status") + arrow(d.str("dst_name"))
	case "ingest_discarded":
		return "uploaded original " + d.str("done_path") + ": " + d.str("status")
	}
	return ""
}
