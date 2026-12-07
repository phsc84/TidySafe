// Package extract turns documents into facts (SPEC §9). iban.go is pure: IBAN validation (§9.5).
package extract

// ibanLengths are the fixed lengths checked by §9.5; other countries accept 15–34.
var ibanLengths = map[string]int{"CH": 21, "LI": 21, "DE": 22, "AT": 20}

// ValidIBAN reports whether s is a normalized IBAN (uppercase, no spaces) whose length fits
// its country (§9.5) and whose mod-97 checksum is 1.
func ValidIBAN(s string) bool {
	if len(s) < 15 || len(s) > 34 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case i < 2 && (c < 'A' || c > 'Z'):
			return false
		case i >= 2 && i < 4 && (c < '0' || c > '9'):
			return false
		case i >= 4 && !(c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'):
			return false
		}
	}
	if n, ok := ibanLengths[s[:2]]; ok && len(s) != n {
		return false
	}
	// mod 97 over the rearranged string, letters as 10..35, digit by digit.
	rem := 0
	for _, c := range s[4:] + s[:4] {
		if c >= 'A' {
			v := int(c-'A') + 10
			rem = (rem*100 + v) % 97
		} else {
			rem = (rem*10 + int(c-'0')) % 97
		}
	}
	return rem == 1
}
