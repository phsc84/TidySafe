package extract

import "testing"

// Valid fixtures are the allowlisted fictitious IBANs (scripts/privacy-allowlist.txt, bank code
// 99999). Invalid variants are derived at run time, so no other IBAN-like literal is committed.
var validIBANs = []string{"LI7899999000000123456", "LI2199999000000777001", "CH1299999000000654321"}

func TestValidIBAN(t *testing.T) {
	for _, s := range validIBANs {
		if !ValidIBAN(s) {
			t.Errorf("ValidIBAN(%s) = false", s)
		}
	}
	flipLast := func(s string) string {
		b := []byte(s)
		b[len(b)-1] = '0' + (b[len(b)-1]-'0'+1)%10
		return string(b)
	}
	base := validIBANs[0]
	invalid := map[string]string{
		"checksum":        flipLast(base),
		"lowercase":       "li" + base[2:],
		"space":           base[:4] + " " + base[4:],
		"CH length":       "CH" + base[2:] + "0",
		"too short":       base[:14],
		"too long":        base + "0000000000000000",
		"letter in check": base[:2] + "A" + base[3:],
		"digit country":   "1" + base[1:],
		"symbol":          base[:10] + "-" + base[11:],
		"empty":           "",
	}
	for name, s := range invalid {
		if ValidIBAN(s) {
			t.Errorf("%s: ValidIBAN(%q) = true", name, s)
		}
	}
}
