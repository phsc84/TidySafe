package api

import (
	"net/url"

	"github.com/phsc84/tidysafe/internal/pipeline"
)

// Creating a rule from a waiting document (§14.2–§14.4). Checking stores nothing. Conditions are sent
// by key, so a full IBAN never reaches the PC unless the user asks to see it.

const rulePhrases = 3

type condRow struct {
	Key, Text string
	Used      bool
}

type changeRow struct{ ID, Name, Category, Issuer string }

type ruleDraftBody struct {
	ID, Name   string
	Categories []option
	Conditions []condRow
	Suggested  bool
	Masked     bool
	Errors     pipeline.FieldErrors

	Checked, OK      bool
	Origin, RuleID   string
	DateOpen         bool
	Matches, Changed int
	Changes          []changeRow
}

// loadRuleDraft shows a draft for the document of an item.
func (s *Server) loadRuleDraft(it reviewItem, dr pipeline.RuleDraft, q url.Values) ruleDraftBody {
	v := s.b.View()
	p, mask := v.Policy, masker(v.Policy, q)
	b := ruleDraftBody{ID: it.ID, Name: mask(it.Name), Categories: categoryChoices(p),
		Suggested: dr.Suggested, Errors: dr.Errors, Checked: dr.Checked, OK: dr.Checked && dr.Origin == "", Origin: dr.Origin, RuleID: dr.ID, DateOpen: dr.DateOpen,
		Matches: dr.Matches, Changed: dr.Changed}
	label := func(category string) string {
		if c, ok := p.Categories[category]; ok {
			return c.Label
		}
		return category
	}
	for _, c := range dr.Conditions {
		shown := mask(c.Value)
		b.Masked = b.Masked || shown != c.Value
		text := ""
		switch c.Key {
		case pipeline.CondIBAN:
			text = "It contains the sender's IBAN " + shown
		case pipeline.CondOwn:
			text = "It contains your account " + p.Accounts[c.Value] + " (" + shown + ")"
		case pipeline.CondSender:
			text = "It names the sender: “" + shown + "”"
		default:
			text = "It contains “" + shown + "”, a word of the category " + label(dr.Category)
		}
		b.Conditions = append(b.Conditions, condRow{Key: c.Key, Text: text, Used: c.Used})
	}
	for _, c := range dr.Changes {
		b.Changes = append(b.Changes, changeRow{ID: c.FileID, Name: mask(c.Name), Category: orDash(label(c.Category)), Issuer: orDash(mask(c.Issuer))})
	}
	return b
}
