package llm

import (
	"encoding/json"
	"testing"
	"unicode/utf8"
)

// What DecodeOutput accepts is one JSON object within the bounds of the schema, whatever the model says.
func FuzzDecodeOutput(f *testing.F) {
	f.Add(`{"category":"rechnung","issuer":"Muster AG","document_date":"2026-11-03","doc_type":"invoice","amount":{"value":"12.50","currency":"CHF"},"confidence":0.9}`)
	f.Add(`{"category":"unknown","issuer":"","document_date":null,"doc_type":"other","amount":null,"confidence":0}`)
	f.Add(`{"category":"unknown","issuer":"","document_date":null,"doc_type":"other","amount":null,"confidence":0}}`)
	cats := []Category{{ID: "rechnung"}, {ID: "steuern"}}
	f.Fuzz(func(t *testing.T, s string) {
		out, err := DecodeOutput([]byte(s), cats)
		if err != nil {
			return
		}
		if !json.Valid([]byte(s)) {
			t.Errorf("accepted, but no JSON: %q", s)
		}
		if out.Category != "rechnung" && out.Category != "steuern" && out.Category != "unknown" {
			t.Errorf("category %q", out.Category)
		}
		if utf8.RuneCountInString(out.Issuer) > 40 || !utf8.ValidString(out.Issuer) {
			t.Errorf("issuer %q", out.Issuer)
		}
		if out.DocumentDate != "" && len(out.DocumentDate) != len("2026-11-03") {
			t.Errorf("date %q", out.DocumentDate)
		}
	})
}
