package rules

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/configs"
	"github.com/phsc84/tidysafe/internal/dates"
)

var cats = map[string]bool{"steuern": true, "versicherung": true, "kreditauszug": true, "kontoauszug": true, "rechnung": true}

func ptr(s string) *string { return &s }

func TestExampleRules(t *testing.T) {
	c, err := Parse(configs.RulesExample, cats)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.File.Rules) < 4 {
		t.Fatalf("%d rules", len(c.File.Rules))
	}
	// r-0001: Musterwerk invoice with a rule date.
	res := c.Evaluate(Doc{TextHead: "Musterwerk Energie AG Rechnung", Text: "Musterwerk Energie AG Abrechnung Rechnungsdatum: 3.11.2026 Seite 1"})
	if res.Winner == nil || res.Winner.ID != "r-0001" || res.ContainsHit != "musterwerk energie ag" {
		t.Fatalf("r-0001: %+v", res)
	}
	if ds := res.Winner.Dates("Rechnungsdatum: 03.11.2026"); len(ds) != 1 || ds[0] != (dates.Date{Y: 2026, M: 11, D: 3}) {
		t.Errorf("rule date (0-padded variant) = %v", ds)
	}
	// A reminder is excluded by not (r-0001).
	if res := c.Evaluate(Doc{TextHead: "Musterwerk Energie AG Mahnung", Text: "rechnung"}); res.Winner != nil {
		t.Errorf("Mahnung matched %s", res.Winner.ID)
	}
	// r-0004 (priority 40) beats r-0002 (100) for the bank's tax statement; r-0002 is shadowed.
	res = c.Evaluate(Doc{TextHead: "Beispielbank Kontoauszug Steuerauszug 2025", IBANs: []string{"LI7899999000000123456"}})
	if res.Winner == nil || res.Winner.ID != "r-0004" || strings.Join(res.Shadowed, ",") != "r-0002" {
		t.Errorf("precedence: %+v", res)
	}
	// r-0003: qr_iban equals, absent QR fields never match.
	if res := c.Evaluate(Doc{QRIBAN: ptr("LI2199999000000777001")}); res.Winner == nil || res.Winner.ID != "r-0003" {
		t.Errorf("qr_iban: %+v", res)
	}
	if res := c.Evaluate(Doc{TextHead: "nothing"}); res.Winner != nil || len(res.Matched) != 0 {
		t.Errorf("no match expected: %+v", res)
	}
}

func rulesYAML(body string) []byte {
	return []byte("version: 1\nrules:\n" + body)
}

const okRule = `  - id: r-0001
    enabled: true
    priority: 10
    match: { field: text, contains: "x" }
    set: { category: rechnung, issuer: Muster }
`

func TestValidation(t *testing.T) {
	tests := map[string]struct{ yaml, want string }{
		"version":         {"version: 2\nrules: []\n", "version must be 1"},
		"unknown key":     {"version: 1\nrules: []\nextra: 1\n", "extra"},
		"bad id":          {strings.Replace(okRule, "r-0001", "rule1", 1), "id must match"},
		"duplicate id":    {okRule + okRule, "duplicate id"},
		"enabled missing": {strings.Replace(okRule, "    enabled: true\n", "", 1), "enabled is required"},
		"priority range":  {strings.Replace(okRule, "priority: 10", "priority: 10001", 1), "priority"},
		"category":        {strings.Replace(okRule, "category: rechnung", "category: other", 1), "not a category"},
		"issuer chars":    {strings.Replace(okRule, "issuer: Muster", "issuer: \"Muster/../x\"", 1), "set.issuer"},
		"issuer long":     {strings.Replace(okRule, "issuer: Muster", "issuer: "+strings.Repeat("a", 41), 1), "set.issuer"},
		"no match":        {strings.Replace(okRule, "    match: { field: text, contains: \"x\" }\n", "", 1), "match is required"},
		"unknown field":   {strings.Replace(okRule, "field: text,", "field: body,", 1), "unknown field"},
		"unknown op":      {strings.Replace(okRule, "contains:", "startswith:", 1), "unknown operator"},
		"two ops":         {strings.Replace(okRule, `contains: "x"`, `contains: "x", equals: "y"`, 1), "exactly one operator"},
		"bad regex":       {strings.Replace(okRule, `contains: "x"`, `regex: "(?<=a)"`, 1), "regex"},
		"long regex":      {strings.Replace(okRule, `contains: "x"`, `regex: "`+strings.Repeat("a", 513)+`"`, 1), "longer than 512"},
		"ibans equals":    {strings.Replace(okRule, "field: text, contains", "field: ibans, equals", 1), "not allowed on ibans"},
		"empty value":     {strings.Replace(okRule, `contains: "x"`, `contains: " "`, 1), "1–200 characters"},
		"any too many":    {strings.Replace(okRule, `contains: "x"`, "contains_any: ["+strings.TrimSuffix(strings.Repeat(`"a",`, 51), ",")+"]", 1), "at most 50"},
		"too deep": {strings.Replace(okRule, `match: { field: text, contains: "x" }`,
			`match: { not: { not: { not: { not: { field: text, contains: "x" } } } } }`, 1), "deeper than 4"},
		"too many nodes": {strings.Replace(okRule, `match: { field: text, contains: "x" }`,
			"match: { any: ["+strings.TrimSuffix(strings.Repeat(`{ field: text, contains: "x" },`, 32), ",")+"] }", 1), "at most 32"},
		"date groups": {okRule + "    date: { regex: '(\\d+)\\.(\\d+)', format: \"2.1.2006\" }\n", "exactly 1 capture group"},
		"date format": {okRule + "    date: { regex: '(\\d+)', format: \"YYYY\" }\n", "does not round-trip"},
		"created_by":  {okRule + "    meta: { created_by: robot }\n", "created_by"},
		"created_at":  {okRule + "    meta: { created_at: yesterday }\n", "RFC 3339"},
		"second doc":  {"version: 1\nrules: []\n---\nversion: 1\n", "single YAML document"},
		"node alone":  {strings.Replace(okRule, `match: { field: text, contains: "x" }`, `match: { all: [], field: text }`, 1), "stand alone"},
		"empty all":   {strings.Replace(okRule, `match: { field: text, contains: "x" }`, `match: { all: [] }`, 1), "at least one node"},
	}
	for name, tc := range tests {
		data := []byte(tc.yaml)
		if !strings.HasPrefix(tc.yaml, "version") {
			data = rulesYAML(tc.yaml)
		}
		_, err := Parse(data, cats)
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want an error containing %q", name, err, tc.want)
		}
	}
	if _, err := Parse(rulesYAML(okRule), cats); err != nil {
		t.Errorf("ok rule: %v", err)
	}
}

func compile(t *testing.T, body string) *Compiled {
	t.Helper()
	c, err := Parse(rulesYAML(body), cats)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func rule(id string, prio int, match, cat, issuer string) string {
	return "  - id: " + id + "\n    enabled: true\n    priority: " + itoa(prio) + "\n    match: " + match +
		"\n    set: { category: " + cat + ", issuer: " + issuer + " }\n"
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestPriorityConflictShadow(t *testing.T) {
	m := `{ field: text, contains: "x" }`
	c := compile(t, rule("r-0002", 5, m, "rechnung", "A")+rule("r-0001", 5, m, "rechnung", "A")+rule("r-0003", 9, m, "steuern", "B"))
	res := c.Evaluate(Doc{Text: "x"})
	if res.Winner == nil || res.Winner.ID != "r-0001" || res.Conflict || strings.Join(res.Shadowed, ",") != "r-0003" {
		t.Errorf("same set: %+v", res) // winner is the first by id within W
	}
	c = compile(t, rule("r-0001", 5, m, "rechnung", "A")+rule("r-0002", 5, m, "rechnung", "B"))
	if res := c.Evaluate(Doc{Text: "x"}); !res.Conflict || res.Winner != nil {
		t.Errorf("issuer differs within W: %+v", res)
	}
	c = compile(t, strings.Replace(rule("r-0001", 1, m, "steuern", "A"), "enabled: true", "enabled: false", 1)+rule("r-0002", 5, m, "rechnung", "A"))
	if res := c.Evaluate(Doc{Text: "x"}); res.Winner == nil || res.Winner.ID != "r-0002" {
		t.Errorf("disabled rule must not count: %+v", res)
	}
}

func TestRuleDates(t *testing.T) {
	c := compile(t, okRule+"    date: { regex: '(?i)datum[:\\s]+(\\d{1,2}\\.\\d{1,2}\\.\\d{4})', format: \"02.01.2006\" }\n")
	r := &c.File.Rules[0]
	tests := map[string]int{
		"Datum: 3.11.2026":                      1, // unpadded variant of a padded format
		"Datum: 03.11.2026 … Datum: 03.11.2026": 1, // same date twice = one
		"Datum: 03.11.2026 Datum: 04.11.2026":   2, // ambiguous (caller → date_ambiguous)
		"kein Datum":                            0, // → generic extractor
		"Datum: 31.02.2026":                     0, // invalid date is dropped
	}
	for text, n := range tests {
		if got := r.Dates(text); len(got) != n {
			t.Errorf("%q: %v, want %d dates", text, got, n)
		}
	}
	if variant("2.1.2006") != "02.01.2006" || variant("02.01.2006") != "2.1.2006" {
		t.Errorf("variant: %q %q", variant("2.1.2006"), variant("02.01.2006"))
	}
}

// A format without a day gives months (C133); names of months are read in German and English.
func TestRuleMonths(t *testing.T) {
	const byName = okRule + "    date: { regex: '(?i)abrechnungsmonat:\\D{0,80}?(\\p{L}+ \\d{4})', format: \"January 2006\" }\n"
	for _, c := range []struct{ rule, text, want string }{
		{byName, "Abrechnungsmonat: September 2026 Kurs vom 15.10.2026", "2026-09"},
		{byName, "Abrechnungsmonat: Personalnummer: Sachbearbeiter/-in: März 2026 4711", "2026-03"}, // read column by column
		{byName, "Abrechnungsmonat: May 2026", "2026-05"},
		{byName, "Abrechnungsmonat: Mai 2026 Abrechnungsmonat: Juni 2026", "2026-05,2026-06"},
		{byName, "Abrechnungsmonat: Seite 2026", ""},
		{byName, "kein Monat", ""},
		{okRule + "    date: { regex: 'Monat (\\S+)', format: \"01.2006\" }\n", "Monat 9.2026", "2026-09"},
		{okRule + "    date: { regex: 'Monat (\\S+ \\d+)', format: \"Jan 2006\" }\n", "Monat Dez 2026", "2026-12"},
		{okRule + "    date: { regex: 'am (\\S+ \\S+ \\d+)', format: \"2. January 2006\" }\n", "am 3. Oktober 2026", "2026-10-03"},
	} {
		r := &compile(t, c.rule).File.Rules[0]
		var got []string
		for _, d := range r.Dates(c.text) {
			got = append(got, d.String())
		}
		if strings.Join(got, ",") != c.want || r.MonthOnly() == strings.Contains(c.rule, "2. January") {
			t.Errorf("%q: %v, want %s", c.text, got, c.want)
		}
	}
	if (&Rule{}).MonthOnly() {
		t.Error("a rule without a date")
	}
}

func FuzzParse(f *testing.F) {
	f.Add(string(configs.RulesExample))
	f.Add(string(rulesYAML(okRule)))
	f.Add("version: 1\nrules:\n  - match: { not: { not: {} } }\n")
	f.Fuzz(func(t *testing.T, s string) {
		c, err := Parse([]byte(s), cats)
		if err != nil {
			return
		}
		c.Evaluate(Doc{Text: s, TextHead: s, Filename: s, IBANs: []string{"LI7899999000000123456"}, QRIBAN: ptr(s)})
		for i := range c.File.Rules {
			c.File.Rules[i].Dates(s)
		}
	})
}

func TestOperators(t *testing.T) {
	c := compile(t, ""+
		rule("r-0001", 1, `{ field: text, contains: "  Strom\tLIEFERUNG " }`, "rechnung", "A")+
		rule("r-0002", 1, `{ field: filename, equals: "Scan  001.PDF" }`, "rechnung", "A")+
		rule("r-0003", 1, `{ field: text, regex: 'Rechnung Nr\. \d+' }`, "rechnung", "A")+
		rule("r-0004", 1, `{ field: ibans, contains_any: ["LI21 9999 9000 0007 7700 1"] }`, "rechnung", "A")+
		rule("r-0005", 1, `{ not: { field: qr_creditor, contains: "x" } }`, "rechnung", "A"))
	// r-0005 matches whenever qr_creditor is absent: "not" on an absent qr field is true (§7.2).
	tests := []struct {
		name string
		doc  Doc
		want string
	}{
		{"contains needs the whole value", Doc{Text: "Die Stromlieferung"}, "r-0005"},
		{"contains is folded and normalized", Doc{Text: "Strom Lieferung Oktober"}, "r-0001,r-0005"},
		{"equals is case-insensitive", Doc{Filename: "scan 001.pdf"}, "r-0002,r-0005"},
		{"equals is whole-value", Doc{Filename: "scan 001.pdf.bak"}, "r-0005"},
		{"regex keeps the case", Doc{Text: "Rechnung Nr. 42"}, "r-0003,r-0005"},
		{"regex is case-sensitive", Doc{Text: "RECHNUNG NR. 42"}, "r-0005"},
		{"ibans: membership", Doc{IBANs: []string{"LI2199999000000777001"}}, "r-0004,r-0005"},
		{"not on a present match", Doc{QRCreditor: ptr("x corp")}, ""},
		{"not on a present non-match", Doc{QRCreditor: ptr("other")}, "r-0005"},
	}
	for _, tc := range tests {
		if got := strings.Join(c.Evaluate(tc.doc).Matched, ","); got != tc.want {
			t.Errorf("%s: matched %q, want %q", tc.name, got, tc.want)
		}
	}
}
