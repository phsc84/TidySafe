package naming

import (
	"errors"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/dates"
)

const (
	ownA = "LI7899999000000123456" // allowlisted fixtures (bank code 99999)
	ownB = "LI2199999000000777001"
	thir = "CH1299999000000654321"
)

func params() Params {
	return Params{
		DirTemplate: "Rechnungen/{year}", NameTemplate: "{date}_{issuer}_{label}", Category: "rechnung", Label: "Rechnung",
		Issuer: "Musterwerk Energie AG", Date: dates.Date{Y: 2026, M: 11, D: 3}, Ext: "pdf",
		Accounts: map[string]string{ownA: "Privat", ownB: "Geschaeft"},
	}
}

func TestTarget(t *testing.T) {
	tests := []struct {
		name          string
		mut           func(*Params)
		dir, fileName string
	}{
		{"document", func(*Params) {}, "Rechnungen/2026", "2026-11-03_Musterwerk-Energie-AG_Rechnung.pdf"},
		{"month folder", func(p *Params) { p.DirTemplate = "Bank/{year}/{month}" }, "Bank/2026/11", "2026-11-03_Musterwerk-Energie-AG_Rechnung.pdf"},
		{"all placeholders", func(p *Params) { p.NameTemplate = "{year}-{month}_{category}_{issuer}" }, "Rechnungen/2026", "2026-11_rechnung_Musterwerk-Energie-AG.pdf"},
		{"statement, one own account", func(p *Params) {
			p.NameTemplate = "{date}_{issuer}_{label}{account?}"
			p.IBANs = []string{thir, ownA}
		}, "Rechnungen/2026", "2026-11-03_Musterwerk-Energie-AG_Rechnung_Privat.pdf"},
		{"statement, two own accounts", func(p *Params) {
			p.NameTemplate = "{date}_{issuer}_{label}{account?}"
			p.IBANs = []string{ownA, ownB}
		}, "Rechnungen/2026", "2026-11-03_Musterwerk-Energie-AG_Rechnung.pdf"},
		{"statement, no own account", func(p *Params) {
			p.NameTemplate = "{date}_{issuer}_{label}{account?}"
			p.IBANs = []string{thir}
		}, "Rechnungen/2026", "2026-11-03_Musterwerk-Energie-AG_Rechnung.pdf"},
		{"suffix", func(p *Params) { p.Suffix = "_2" }, "Rechnungen/2026", "2026-11-03_Musterwerk-Energie-AG_Rechnung_2.pdf"},
		{"jpg", func(p *Params) { p.Ext = "jpg" }, "Rechnungen/2026", "2026-11-03_Musterwerk-Energie-AG_Rechnung.jpg"},
	}
	for _, tc := range tests {
		p := params()
		tc.mut(&p)
		dir, name, err := Target(p)
		if err != nil || dir != tc.dir || name != tc.fileName {
			t.Errorf("%s: %q %q %v, want %q %q", tc.name, dir, name, err, tc.dir, tc.fileName)
		}
	}
}

func TestTargetLimitsAndSafety(t *testing.T) {
	p := params()
	p.NameTemplate = "{date}_{issuer}_" + strings.Repeat("x", 60) + "_{label}"
	p.Issuer = strings.Repeat("Ä", 40) // 80 bytes after sanitizing
	_, name, err := Target(p)
	base := strings.TrimSuffix(name, ".pdf")
	if err != nil || len(base) > MaxBaseBytes || !strings.Contains(name, "_Rechnung") || !strings.HasPrefix(name, "2026-11-03_Ä") {
		t.Errorf("issuer not shortened to fit: %q (%d bytes) %v", name, len(base), err)
	}
	p = params()
	p.NameTemplate = "{date}_" + strings.Repeat("y", 120)
	if _, _, err := Target(p); !errors.Is(err, ErrNameTooLong) {
		t.Errorf("too long without issuer: %v", err)
	}
	for tpl, want := range map[string]error{
		"{date}/../{issuer}": ErrBadName,
		".{date}_{issuer}":   ErrBadName,
		"{date}_{amount}":    ErrPlaceholder,
	} {
		p = params()
		p.NameTemplate = tpl
		if _, _, err := Target(p); !errors.Is(err, want) {
			t.Errorf("name %q: %v, want %v", tpl, err, want)
		}
	}
	for tpl, want := range map[string]error{"Rechnungen//{year}": ErrBadName, "../{year}": ErrBadName, "{issuer}": ErrPlaceholder} {
		p = params()
		p.DirTemplate = tpl
		if _, _, err := Target(p); !errors.Is(err, want) {
			t.Errorf("dir %q: %v, want %v", tpl, err, want)
		}
	}
	p = params()
	p.Issuer = "///"
	if _, _, err := Target(p); !errors.Is(err, ErrInvalidIssuer) {
		t.Errorf("empty issuer: %v", err)
	}
}

func TestReviewName(t *testing.T) {
	id := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	tests := map[string]string{
		"Scan 2026-11-03 (1).pdf":         "0123456789ab_Scan-2026-11-03-1.pdf",
		"../../etc/passwd.pdf":            "0123456789ab_passwd.pdf",
		"___.pdf":                         "0123456789ab.pdf",
		strings.Repeat("ü", 100) + ".pdf": "0123456789ab_" + strings.Repeat("ü", 40) + ".pdf", // sanitizer caps at 40 runes
	}
	for orig, want := range tests {
		if got := ReviewName(id, orig, "pdf"); got != want {
			t.Errorf("ReviewName(%q) = %q, want %q", orig, got, want)
		}
		if got := ReviewName(id, orig, "pdf"); len(got) > MaxReviewNameBytes {
			t.Errorf("%q longer than %d bytes", got, MaxReviewNameBytes)
		}
	}
}

func FuzzRender(f *testing.F) {
	for _, s := range []string{"{date}_{issuer}_{label}{account?}", "{year}/{month}", "{", "{}{{x}}", "a/{date}"} {
		f.Add(s, "Musterwerk")
	}
	f.Fuzz(func(t *testing.T, tpl, issuer string) {
		p := params()
		p.NameTemplate, p.Issuer = tpl, issuer
		dir, name, err := Target(p)
		if err != nil {
			return
		}
		if checkSegment(name) != nil || len(strings.TrimSuffix(name, ".pdf")) > MaxBaseBytes || dir != "Rechnungen/2026" {
			t.Fatalf("unsafe result %q / %q", dir, name)
		}
	})
}
