package naming

import (
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/phsc84/tidysafe/internal/dates"
)

// Paid are the values in the name of a paid invoice: <sender>_<payment date>_<payment method>,
// e.g. "Muster & Co_2026-11-20_Hausbank" (C44).
type Paid struct {
	Sender  string     // as written
	Date    dates.Date // the payment date
	Payment string     // the method as in the policy; "" if the name has none, or several
}

var paidRE = regexp.MustCompile(`^(.+?)_(\d{4})-(\d{2})-(\d{2})(?:_(.+))?$`)

// ParsePaid reads a base name without extension. payments are the known methods; other parts
// after the date ("2-Rechnung", "Garantie") are ignored.
func ParsePaid(base string, payments map[string]string) (Paid, bool) {
	m := paidRE.FindStringSubmatch(norm.NFC.String(base))
	if m == nil {
		return Paid{}, false
	}
	y, _ := strconv.Atoi(m[2])
	mo, _ := strconv.Atoi(m[3])
	d, _ := strconv.Atoi(m[4])
	p := Paid{Sender: strings.TrimSpace(m[1]), Date: dates.Date{Y: y, M: mo, D: d}}
	if _, err := CheckNameOverride(p.Sender); err != nil || len([]rune(p.Sender)) > 40 || !p.Date.Valid() {
		return Paid{}, false
	}
	found := map[string]bool{}
	for _, part := range strings.Split(m[5], "_") {
		for name := range payments {
			if strings.EqualFold(norm.NFC.String(name), strings.TrimSpace(part)) {
				found[name] = true
			}
		}
	}
	if len(found) == 1 {
		for name := range found {
			p.Payment = name
		}
	}
	return p, true
}
