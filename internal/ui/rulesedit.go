package ui

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strconv"

	"github.com/phsc84/tidysafe/internal/pipeline"
)

// The rules editor (§14.5, §18.5, C107): the whole rules.yaml in a form, Check and Save.

// maxRulesFormBytes is the form limit of the editor (§18.4).
const maxRulesFormBytes = 256 << 10

type rulesEditBody struct {
	Text, Version, CSRF string
	NextID              string
	Problems            []pipeline.RulesProblem
	Valid               string // the result of Check when there is no problem
	Disabled            bool   // halted or kill switch: Save is refused
	Edit                editHint
}

func (s *Server) rulesEditPage(w http.ResponseWriter, r *http.Request, user string) {
	v := s.b.View()
	text, version, err := pipeline.ReadRules(v.Policy)
	if err != nil {
		s.log.Error("rules.yaml not readable", "error", err.Error())
		s.message(w, r, user, http.StatusInternalServerError, "rules.yaml cannot be read", "See the log on the Mac.")
		return
	}
	c := pipeline.CheckRulesText(v.Policy, text)
	s.renderRulesEdit(w, r, user, http.StatusOK, string(text), version, c, false, nil)
}

func (s *Server) rulesEdit(w http.ResponseWriter, r *http.Request, user string) {
	v := s.b.View()
	text := pipeline.NormalizeRulesText(r.PostFormValue("text"))
	version := r.PostFormValue("version")
	switch r.PostFormValue("action") {
	case "check":
		c := pipeline.CheckRulesText(v.Policy, text)
		code := http.StatusOK
		if len(c.Problems) > 0 {
			code = http.StatusUnprocessableEntity
		}
		s.renderRulesEdit(w, r, user, code, string(text), version, c, true, nil)
		return
	case "save":
	default:
		s.message(w, r, user, http.StatusBadRequest, "Form not accepted", "The form could not be read. Nothing was changed.")
		return
	}
	if locked(v) {
		s.renderRulesEdit(w, r, user, http.StatusLocked, string(text), version, pipeline.CheckRulesText(v.Policy, text), false,
			&flash{Error: true, Text: "Nothing was saved. Resume TidySafe on the Mac first."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), commandTimeout)
	defer cancel()
	saved, err := s.b.SaveRules(ctx, text, version, "ui:"+user)
	switch {
	case errors.Is(err, pipeline.ErrRulesInvalid):
		s.renderRulesEdit(w, r, user, http.StatusUnprocessableEntity, string(text), version, saved.Check, false,
			&flash{Error: true, Text: "Nothing was saved. Please correct the problems below."})
		return
	case err != nil:
		code, msg, _ := s.explain(err)
		if code == http.StatusInternalServerError {
			msg = "Nothing was saved; see the log on the Mac."
		}
		s.renderRulesEdit(w, r, user, code, string(text), version, pipeline.CheckRulesText(v.Policy, text), false, &flash{Error: true, Text: msg})
		return
	case saved.Unchanged:
		s.redirect(w, r, "/rules", "Nothing changed.")
		return
	case saved.CommitFailed:
		s.redirect(w, r, "/rules", "Saved; the rules are in force. git did not record the change; see the log on the Mac.")
		return
	}
	s.redirect(w, r, "/rules", "Saved, commit "+saved.Commit[:min(len(saved.Commit), 7)]+". Waiting documents are checked again within a minute.")
}

func (s *Server) renderRulesEdit(w http.ResponseWriter, r *http.Request, user string, code int, text, version string, c pipeline.RulesCheck, checked bool, fl *flash) {
	v := s.b.View()
	b := rulesEditBody{Text: text, Version: version, NextID: c.NextID, Problems: c.Problems, Disabled: locked(v),
		CSRF: s.csrfToken(user, "/rules/edit", s.clk.Now()),
		Edit: newEditHint(v.Policy, path.Join(v.Policy.Paths.RulesRepo, pipeline.RulesFile), "tidysafe", "The command asks for your Mac password.")}
	if checked && len(c.Problems) == 0 {
		b.Valid = "Valid: " + strconv.Itoa(c.Rules) + " rule"
		if c.Rules != 1 {
			b.Valid += "s"
		}
		b.Valid += ". Nothing is saved until you press Save."
	}
	s.render(w, r, code, "rulesedit", "/rules", user, page{Title: "Edit rules.yaml", Crumb: "Edit rules.yaml", Parent: &navItem{Name: "Rules", Path: "/rules"},
		Desc: "The rules file as it is. Check finds mistakes; Save puts the rules in force and records the change.", Script: true, Flash: fl, Body: b})
}
