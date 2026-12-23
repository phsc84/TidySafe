package pcapp

import (
	"fmt"
	"strings"

	"github.com/phsc84/tidysafe/internal/wire"
)

// Balloon texts carry counts and kinds only (§20.7.4): no names, issuers, paths or amounts.

// SummaryText is the summary balloon for counts accumulated since the last one.
func SummaryText(c wire.Counts, dryRun bool) (title, text string) {
	var head, body []string
	n := func(k int, one, many string) string {
		if k == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %s", k, many)
	}
	if dryRun {
		if f := filed(c); f > 0 {
			head = append(head, fmt.Sprintf("%d would be filed", f))
		}
		if c.Review > 0 {
			head = append(head, fmt.Sprintf("%d would need you", c.Review))
		}
	} else {
		if f := filed(c); f > 0 {
			head = append(head, fmt.Sprintf("%d filed", f))
		}
		if c.Review > 0 {
			head = append(head, fmt.Sprintf("%d to review", c.Review))
		}
	}
	if c.Duplicate > 0 {
		head = append(head, n(c.Duplicate, "duplicate", "duplicates"))
	}
	if c.Errors > 0 {
		head = append(head, n(c.Errors, "error", "errors"))
	}
	if filed(c) > 0 {
		var split []string
		for _, p := range []struct {
			k    int
			what string
		}{{c.FiledRule, "by rule"}, {c.FiledArchive, "like earlier documents"}, {c.FiledLLM, "by the model"}, {c.FiledUser, "by you"}} {
			if p.k > 0 {
				split = append(split, fmt.Sprintf("%d %s", p.k, p.what))
			}
		}
		body = append(body, strings.Join(split, ", "))
	}
	if c.Ingested > 0 {
		body = append(body, n(c.Ingested, "upload taken in", "uploads taken in"))
	}
	if c.RulesCreated > 0 {
		body = append(body, n(c.RulesCreated, "new rule", "new rules"))
	}
	if len(head) == 0 { // only uploads or rules
		head = append(head, "activity")
	}
	if dryRun {
		body = append(body, "Dry run: nothing was moved")
	}
	return "TidySafe: " + strings.Join(head, " · "), strings.Join(body, ". ")
}

// AttentionText lists attention kinds with their counts, e.g. "halted · review open (3)".
func AttentionText(items []wire.SummaryAttention) string {
	parts := make([]string, 0, len(items))
	for _, it := range items {
		p := strings.ReplaceAll(it.Kind, "_", " ")
		if it.Count > 0 {
			p += fmt.Sprintf(" (%d)", it.Count)
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, " · ")
}
