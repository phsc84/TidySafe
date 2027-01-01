package api

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/places"
	"github.com/phsc84/tidysafe/internal/wire"
)

// Which account a waiting document belongs to, and where the values of its proposal stand on the page images
// (SPEC-gui §18.6.3, C245).

// accountLine names the own account of a document (§10.8), or says why there is none.
func accountLine(p *config.Policy, show func(string) string, text string) *wire.Fact {
	if len(p.Accounts) == 0 {
		return nil
	}
	f := &wire.Fact{Name: "Account"}
	named := func(iban string) string {
		if label := p.Accounts[iban]; label != "" {
			return label + ", " + show(iban)
		}
		return show(iban)
	}
	a := extract.FindAccount(text, p.Accounts)
	switch a.Why {
	case extract.WhyNoIBAN:
		f.Text = "No IBAN in the document"
	case extract.WhyForeign:
		f.Text = "No IBAN of your accounts"
	case extract.WhySeveral:
		var all []string
		for _, iban := range a.Asked {
			all = append(all, named(iban))
		}
		f.Text, f.Tone = "Not clear, several of your accounts: "+strings.Join(all, "; "), wire.ToneWarning
	case extract.WhySecond:
		f.Text, f.Tone = "Not clear, another IBAN stands before yours: "+named(a.Asked[1]), wire.ToneWarning
	default:
		f.Text = named(a.Own)
	}
	return f
}

// v1Places answers with places only; no text of the document leaves the Mac this way.
func (s *Server) v1Places(w http.ResponseWriter, r *http.Request) error {
	it, err := s.loadItem(r.PathValue("id"))
	if err != nil {
		return readError(err, noItemText)
	}
	ctx, cancel := commandContext(r)
	defer cancel()
	words, err := s.b.Words(ctx, it.FileID)
	if err != nil {
		return documentError(err)
	}
	p := s.b.View().Policy
	w100 := dates.Window{Today: dates.FromTime(s.clk.Now().In(p.Location)), PastYears: 100, FutureDays: 400} // any date a proposal can have
	return answer(s, w, wire.Places{Account: foundAccount(words, s.b.Text(it.FileID), p.Accounts), Date: foundDate(words, it.Proposal, w100),
		Sender: foundSender(words, it.Proposal)})
}

func foundAccount(words [][]extract.Word, text string, accounts map[string]string) wire.Found {
	a := extract.FindAccount(text, accounts)
	if a.Own != "" {
		return found(words, places.IBANs(words, []string{a.Own}))
	}
	if len(a.Asked) == 0 {
		return wire.Found{Text: "No own account"}
	}
	f := found(words, places.IBANs(words, a.Asked))
	f.Text = "Not clear. " + f.Text
	return f
}

const nothingProposed = "Nothing proposed"

func foundDate(words [][]extract.Word, pr *decide.Proposal, w dates.Window) wire.Found {
	if pr == nil || pr.Date == "" {
		return wire.Found{Text: nothingProposed}
	}
	date, err := dates.Parse(pr.Date)
	if err != nil {
		return wire.Found{Text: nothingProposed}
	}
	if date.MonthOnly() {
		return wire.Found{Text: "Only the month is known"}
	}
	return found(words, places.Date(words, date, w, pr.DateSource == decide.DateFromGeneric))
}

func foundSender(words [][]extract.Word, pr *decide.Proposal) wire.Found {
	if pr == nil || pr.Issuer == "" && pr.IssuerText == "" {
		return wire.Found{Text: nothingProposed}
	}
	return found(words, places.Sender(words, pr.IssuerText, pr.Issuer))
}

// found says on which pages a value stands.
func found(words [][]extract.Word, at []places.Spot) wire.Found {
	if len(at) == 0 {
		for _, page := range words {
			if len(page) > 0 {
				return wire.Found{Text: "Not on the pages shown"}
			}
		}
		return wire.Found{Text: "No text on the pages shown"}
	}
	var f wire.Found
	var pages []string
	for i, s := range at {
		f.At = append(f.At, wire.Spot(s))
		if i == 0 || at[i-1].Page != s.Page {
			pages = append(pages, fmt.Sprint(s.Page))
		}
	}
	last := len(pages) - 1
	if f.Text = "Page " + pages[0]; last > 0 {
		f.Text = "Pages " + strings.Join(pages[:last], ", ") + " and " + pages[last]
	}
	return f
}
