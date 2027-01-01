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
	if text := eventTexts[event]; text != nil {
		return text(data)
	}
	return ""
}

// eventTexts words the data of each event.
var eventTexts = map[string]func(d eventData) string{
	"daemon_started":  func(d eventData) string { return "TidySafe " + d.str("tidysafe_version") + " started" },
	"daemon_stopped":  func(d eventData) string { return "TidySafe stopped" + paren(d.str("signal")) },
	"config_loaded":   func(d eventData) string { return "configuration loaded" + paren(d.str("trigger")) },
	"config_rejected": func(eventData) string { return "configuration refused, the previous one stays active" },
	"mode_changed":    func(d eventData) string { return "mode " + d.str("from") + arrow(d.str("to")) },
	"run_started":     func(d eventData) string { return "run started" + paren(d.str("trigger")) },
	"run_finished":    runFinishedText,

	"file_detected":   func(d eventData) string { return "new file " + d.str("original_name") },
	"file_skipped":    func(d eventData) string { return d.str("original_name") + " skipped" + paren(d.str("reason")) },
	"file_deferred":   func(d eventData) string { return d.str("original_name") + " waits" + paren(d.str("reason")) },
	"extraction_done": extractionText,
	"classification":  classificationText,
	"decision":        decisionText,

	"mkdir":         func(d eventData) string { return "folder created: " + d.place("dir") },
	"action_intent": intentText,
	"action_result": resultText,

	"review_created":  func(d eventData) string { return "in review as " + d.str("review_id") + paren(d.str("reason")) },
	"review_resolved": resolvedText,
	"undo":            func(d eventData) string { return "back to review as " + d.str("review_id") },
	"retry":           func(eventData) string { return "tried again" },

	"rule_proposed": func(d eventData) string { return "rule drafted" + paren(d.str("review_id")) },
	"rule_created":  func(d eventData) string { return "rule " + d.str("rule_id") + " created" },
	"rules_edited":  rulesEditedText,

	"archive_moved":   archiveMovedText,
	"archive_removed": func(d eventData) string { return "you deleted " + orDash(d.place("from")) },
	"archive_added":   archiveAddedText,
	"archive_sync_done": func(d eventData) string {
		return fmt.Sprintf("archive compared: %s moved, %s deleted, %s added", d.str("moved"), d.str("removed"), d.str("added"))
	},

	"health":            healthText,
	"attention_changed": attentionText,
	"log_seen":          func(d eventData) string { return "log seen up to seq " + d.str("to_seq") },
	"seen":              func(d eventData) string { return "seen up to seq " + d.str("to_seq") },
	"kill_switch":       func(d eventData) string { return "kill switch " + either(d["present"] == true, "on", "off") },
	"halted":            func(d eventData) string { return "stopped: " + d.str("reason") + paren(d.str("detail")) },
	"resumed":           func(eventData) string { return "resumed" },
	"journal_repaired":  func(eventData) string { return "incomplete last line of the journal removed" },
	"error": func(d eventData) string {
		return componentName(d.str("component")) + ": " + d.str("code") + paren(d.str("message"))
	},

	"ingest_started":  func(eventData) string { return "upload agent started" },
	"ingest_stopped":  func(d eventData) string { return "upload agent stopped" + paren(d.str("reason")) },
	"ingest_intent":   uploadText,
	"ingest_deferred": uploadText,
	"ingest_result":   func(d eventData) string { return "upload " + d.str("status") + arrow(d.str("dst_name")) },
	"ingest_discarded": func(d eventData) string {
		return "uploaded original " + d.str("done_path") + ": " + d.str("status")
	},
}

func runFinishedText(d eventData) string {
	var c pipeline.RunCounts
	raw, _ := json.Marshal(d["counts"])
	json.Unmarshal(raw, &c)
	return "run finished: " + runText(c)
}

func extractionText(d eventData) string {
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
}

func classificationText(d eventData) string {
	if d["archive_signal_conflict"] == true {
		return "looks like another category than the earlier documents of this sender"
	}
	how := methodNames[d.str("method")]
	if id := d.str("rule_id"); id != "" {
		how = "rule " + id
	}
	return d.values() + paren(how)
}

func decisionText(d eventData) string {
	if d.str("mode") == config.ModeDryRun {
		switch d.str("decision") {
		case "file":
			return "would be filed"
		case "review":
			return "would need you" + paren(shortReason(d.str("reason")))
		}
	}
	return "decided: " + d.str("decision") + paren(d.str("reason"))
}

func intentText(d eventData) string {
	if d.str("op") == "purge" {
		return "about to remove " + d.place("src")
	}
	return "about to move" + arrow(d.place("dst"))
}

func resultText(d eventData) string {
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
}

func resolvedText(d eventData) string {
	t := map[string]string{"approve": "approved", "file": "filed by you", "unfile": "left unfiled", "reopen": "opened again",
		"vanished": "the file is no longer in review"}[d.str("action")]
	v, _ := d["values"].(map[string]any)
	if s := eventData(v).values(); s != "" {
		t += ": " + s
	}
	return t + paren(d.str("review_id"))
}

func rulesEditedText(d eventData) string {
	var parts []string
	for _, k := range []string{"added", "changed", "removed"} {
		if ids := d.list(k); len(ids) > 0 {
			parts = append(parts, strings.Join(ids, ", ")+" "+k)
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
}

func archiveMovedText(d eventData) string {
	from := d.place("from")
	if from == "" {
		from = "it"
	}
	return "you moved " + from + arrow(d.place("to"))
}

func archiveAddedText(d eventData) string {
	if d.str("trigger") == pipeline.TriggerIndexArchive {
		return "found in the archive: " + d.place("to")
	}
	return "you added " + d.place("to")
}

func healthText(d eventData) string {
	if d["ok"] == true {
		return componentName(d.str("component")) + " works"
	}
	return componentName(d.str("component")) + " has a problem" + paren(d.str("detail"))
}

func attentionText(d eventData) string {
	t := attentionTexts[d.str("kind")][0]
	if t == "" {
		t = d.str("kind")
	}
	if d["active"] == true {
		return t + paren(d.str("detail"))
	}
	return "solved: " + t
}

func uploadText(d eventData) string { return "upload " + d.str("src_name") + paren(d.str("reason")) }
