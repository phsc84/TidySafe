package pipeline

import (
	"strings"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/naming"
)

// withScheme sets the folder and name template of a category, replaced per field by the learned
// patterns (§10.8 step 6, §11.1). A pattern that no longer renders safely is ignored.
func withScheme(p *config.Policy, params naming.Params, dirPattern, namePattern string) naming.Params {
	cat := p.Categories[params.Category]
	params.DirTemplate, params.NameTemplate, params.Label, params.Accounts = cat.Dir, p.NameTemplates[cat.Template], cat.Label, p.Accounts
	if dirPattern != "" {
		q := params
		q.DirTemplate = dirPattern
		if _, _, err := naming.Target(q); err == nil && p.Paths.InArchive(dirPattern) {
			params = q
		}
	}
	if namePattern != "" {
		q := params
		q.NameTemplate = namePattern
		if _, _, err := naming.Target(q); err == nil {
			params = q
		}
	}
	return params
}

// folderYear is the year of a document's folder in its category: 0 for that of its date.
func folderYear(p *config.Policy, category, text string, date dates.Date) int {
	if !p.Categories[category].TaxYear {
		return 0
	}
	return dates.AboutYear(text, date)
}

// folderDate is the date from which a folder teaches its scheme: in a category by tax year, 2025 is
// {year} for a document of January 2026 about 2025.
func folderDate(p *config.Policy, category, text string, date dates.Date) dates.Date {
	if y := folderYear(p, category, text, date); y != 0 {
		date.Y = y
	}
	return date
}

// keptScheme is the learned scheme a resolution keeps: the proposal's, as long as the user stays
// with the proposed category, or chooses one where a precedent left it open (C125).
func keptScheme(prop *decide.Proposal, category string) (dirPattern, namePattern string) {
	if prop == nil || prop.Category != category && prop.Category != "" {
		return "", ""
	}
	return prop.DirPattern, naming.FreeDate(prop.NamePattern)
}

// ComputedParams are the naming inputs of a resolution without folder and name set by the user:
// what the review form shows as target and Resolve uses (§11.1, §14.1). text is the document's
// text (own accounts), ext its extension, own the result of OwnSchemes. known is false if the
// folder of the document's account or client is not known: the user must enter it (C42).
func ComputedParams(p *config.Policy, v ResolveValues, date dates.Date, prop *decide.Proposal, own map[string]Scheme, text, ext string) (params naming.Params, known bool) {
	s, known := schemeOf(p, v.Category, prop, own)
	return withScheme(p, naming.Params{Category: v.Category, Issuer: v.Issuer, Date: date, Year: folderYear(p, v.Category, text, date), IBANs: extract.IBANs(text), Payment: v.Payment, Note: strings.Trim(v.Suffix, "_ "), Ext: ext}, s.Dir, s.Name), known
}
