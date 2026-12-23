package ui

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/phsc84/tidysafe/internal/pipeline"
)

// Creating a rule from a review item (§14.2–§14.4, §18.5). Checking is a GET that stores nothing;
// what was checked is what gets created. Conditions are sent by key, so a full IBAN never reaches
// the browser unless the user asks to see it.

const rulePhrases = 3

type condRow struct {
	Key, Text string
	Used      bool
}

type phraseRow struct {
	Value, Error string
}

type changeRow struct{ ID, Name, Category, Issuer string }

type ruleDraftBody struct {
	ID, Name         string
	Categories       []option
	Issuer, Priority string
	Conditions       []condRow
	Phrases          []phraseRow
	More             bool
	Suggested        bool
	Masked           bool
	Errors           pipeline.FieldErrors

	Checked, OK      bool
	Origin, RuleID   string
	DateOpen         bool
	Matches, Changed int
	Changes          []changeRow
	Hidden           []fact // the checked values, for the form that creates the rule
	CSRF             string
	Disabled         bool
}

// ruleInput reads the form; without any of its fields TidySafe proposes.
func ruleInput(v url.Values) pipeline.RuleInput {
	in := pipeline.RuleInput{Category: strings.TrimSpace(v.Get("category")), Issuer: strings.TrimSpace(v.Get("issuer")), Use: v["use"], Phrases: v["p"],
		Proposed: !v.Has("priority")}
	if len(in.Phrases) > rulePhrases {
		in.Phrases = in.Phrases[:rulePhrases]
	}
	var err error
	if in.Priority, err = strconv.Atoi(strings.TrimSpace(v.Get("priority"))); err != nil {
		in.Priority = -1 // not a number: refused with the allowed range
	}
	return in
}

func (s *Server) ruleDraftPage(w http.ResponseWriter, r *http.Request, user string) {
	ctx, cancel := context.WithTimeout(r.Context(), commandTimeout)
	defer cancel()
	dr, err := s.b.DraftRule(ctx, r.PathValue("id"), ruleInput(r.URL.Query()))
	s.renderRuleDraft(w, r, user, http.StatusOK, dr, err)
}

func (s *Server) createRule(w http.ResponseWriter, r *http.Request, user string) {
	ctx, cancel := context.WithTimeout(r.Context(), commandTimeout)
	defer cancel()
	in := ruleInput(r.PostForm)
	in.Proposed = false
	dr, err := s.b.CreateRule(ctx, r.PathValue("id"), in, r.PostFormValue("accept") != "", "ui:"+user)
	if err != nil {
		s.renderRuleDraft(w, r, user, http.StatusConflict, dr, err)
		return
	}
	s.redirect(w, r, "/rules/"+dr.ID, "The rule "+dr.ID+" is in force. Waiting documents are checked again within a minute.")
}

func (s *Server) renderRuleDraft(w http.ResponseWriter, r *http.Request, user string, code int, dr pipeline.RuleDraft, err error) {
	id := r.PathValue("id")
	it, lerr := s.loadItem(id)
	if lerr != nil {
		s.noItem(w, r, user, lerr)
		return
	}
	var fl *flash
	if err != nil {
		var text string
		if code, text, _ = s.explain(err); code == http.StatusUnprocessableEntity {
			text = "The rule was not created. Please correct the marked fields."
		}
		fl = &flash{Error: true, Text: text}
	}
	b := s.loadRuleDraft(it, dr, r.URL.Query())
	b.CSRF = s.csrfToken(user, "/waiting/"+id+"/rule", s.clk.Now())
	s.render(w, r, code, "ruledraft", "/", user, page{Title: "New rule", Crumb: "New rule", Parent: &navItem{Name: id, Path: "/waiting/" + id},
		Desc: "For documents like " + b.Name + ".", Flash: fl, Body: b})
}

// loadRuleDraft shows a draft for the document of an item.
func (s *Server) loadRuleDraft(it reviewItem, dr pipeline.RuleDraft, q url.Values) ruleDraftBody {
	v := s.b.View()
	p, mask := v.Policy, masker(v.Policy, q)
	b := ruleDraftBody{ID: it.ID, Name: mask(it.Name), Categories: categoryChoices(p, dr.Category), Issuer: dr.Issuer, Priority: strconv.Itoa(dr.Priority),
		Suggested: dr.Suggested, Errors: dr.Errors, Checked: dr.Checked, OK: dr.Checked && dr.Origin == "", Origin: dr.Origin, RuleID: dr.ID, DateOpen: dr.DateOpen,
		Matches: dr.Matches, Changed: dr.Changed, Disabled: locked(v)}
	b.More = dr.Errors["priority"] != "" || dr.Checked && dr.Origin != ""
	label := func(category string) string {
		if c, ok := p.Categories[category]; ok {
			return c.Label
		}
		return category
	}
	b.Hidden = []fact{{"category", dr.Category}, {"issuer", dr.Issuer}, {"priority", b.Priority}}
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
		if c.Used {
			b.Hidden = append(b.Hidden, fact{"use", c.Key})
		}
	}
	for i := range rulePhrases {
		row := phraseRow{Error: dr.Errors["phrase"+strconv.Itoa(i)]}
		if i < len(dr.Phrases) {
			row.Value = dr.Phrases[i]
		}
		b.Phrases = append(b.Phrases, row)
		if row.Value != "" {
			b.Hidden = append(b.Hidden, fact{"p", row.Value})
		}
	}
	for _, c := range dr.Changes {
		b.Changes = append(b.Changes, changeRow{ID: c.FileID, Name: mask(c.Name), Category: orDash(label(c.Category)), Issuer: orDash(mask(c.Issuer))})
	}
	return b
}
