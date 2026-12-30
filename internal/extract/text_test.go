package extract

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func TestDetectType(t *testing.T) {
	tests := map[string]struct {
		head []byte
		want FileType
	}{
		"pdf":      {[]byte("%PDF-1.7\n%"), TypePDF},
		"jpeg":     {[]byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 0x10}, TypeJPEG},
		"png":      {[]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0}, TypePNG},
		"tiff le":  {[]byte{'I', 'I', 0x2A, 0x00, 8}, TypeTIFF},
		"tiff be":  {[]byte{'M', 'M', 0x00, 0x2A, 0}, TypeTIFF},
		"heic":     {[]byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00"), TypeHEIC},
		"mif1":     {[]byte("\x00\x00\x00\x18ftypmif1\x00\x00\x00\x00"), TypeHEIC},
		"avif":     {[]byte("\x00\x00\x00\x18ftypavif\x00\x00\x00\x00"), ""},
		"zip":      {[]byte("PK\x03\x04"), ""},
		"empty":    {nil, ""},
		"html pdf": {[]byte(" %PDF-1.7"), ""}, // magic must be at offset 0
	}
	for name, tc := range tests {
		if got := DetectType(tc.head); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestExtensionMatches(t *testing.T) {
	ok := map[string]FileType{"a.pdf": TypePDF, "A.PDF": TypePDF, "x.jpg": TypeJPEG, "x.JPEG": TypeJPEG,
		"s.tif": TypeTIFF, "s.tiff": TypeTIFF, "p.png": TypePNG, "i.HEIC": TypeHEIC}
	for name, typ := range ok {
		if !ExtensionMatches(name, typ) {
			t.Errorf("%s should match %s", name, typ)
		}
	}
	bad := map[string]FileType{"a.jpg": TypePDF, "a": TypePDF, "a.pdf.exe": TypePDF, "x.png": TypeJPEG, "a.pdf": ""}
	for name, typ := range bad {
		if ExtensionMatches(name, typ) {
			t.Errorf("%s must not match %q", name, typ)
		}
	}
	if TypeJPEG.Ext() != "jpg" || TypeTIFF.Ext() != "tif" || TypePDF.Ext() != "pdf" {
		t.Error("archive extensions (§11)")
	}
}

func TestNormalize(t *testing.T) {
	tests := map[string]string{
		"  Rechnung\t\n Nr.  42 ":              "Rechnung Nr. 42",
		"Rech-\nnung":                          "Rechnung",
		"Rech- \nnung":                         "Rech- nung", // only "-" directly before the newline
		"CH-\nBank":                            "CH- Bank",   // uppercase after the break: a real hyphen
		"2026-\n11":                            "2026- 11",   // digit before: not a hyphenation
		"Ver-\nsi-\nche-\nrung":                "Versicherung",
		"Mu\u0308ller":                         "Müller",
		"Rech\u00ADnung\u200B":                 "Rechnung",
		"\uFEFFStart":                          "Start",
		"Konto\u200Ein\u200Fha\u2060ber\u061C": "Kontoinhaber",
		"evil\u202Etxt.exe":                    "evil txt.exe",
		"a\u2067b":                             "a b",
		"bad \xff byte":                        "bad \uFFFD byte",
		"no\u00A0break\u2003em":                "no break em",
		"":                                     "",
	}
	for in, want := range tests {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
	if got := TextHead("Grüezi mitenand", 6); got != "Grüezi" {
		t.Errorf("TextHead = %q", got)
	}
	if got := TextHead("kurz", 100); got != "kurz" {
		t.Errorf("TextHead short = %q", got)
	}
}

func TestIBANs(t *testing.T) {
	a, b, c := validIBANs[0], validIBANs[1], validIBANs[2] // LI, LI, CH (allowlisted fixtures)
	spaced := func(s string) string {
		var parts []string
		for i := 0; i < len(s); i += 4 {
			parts = append(parts, s[i:min(i+4, len(s))])
		}
		return strings.Join(parts, " ")
	}
	text := "Konto " + spaced(c) + " zugunsten " + strings.ToLower(a) + ", nochmals " + spaced(c) + ".\n" +
		"OCR-Rest: " + b + "XYZ7 und ungültig " + c[:len(c)-1] + "9"
	got := IBANs(text)
	want := []string{b, a, c} // sorted: LI21…, LI78…, CH12…? check below
	sortStrings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("IBANs = %v, want %v", got, want)
	}
	if got := IBANs("RECHNUNG" + c); len(got) != 0 {
		t.Errorf("glued to a word: %v (needs a non-alphanumeric before)", got)
	}
	if got := IBANs(""); len(got) != 0 {
		t.Errorf("empty: %v", got)
	}
}

func sortStrings(s []string) {
	for i := range s {
		for j := i + 1; j < len(s); j++ {
			if s[j] < s[i] {
				s[i], s[j] = s[j], s[i]
			}
		}
	}
}

func FuzzNormalize(f *testing.F) {
	for _, s := range []string{"Rech-\nnung", "a\u202Eb", "\xff\xfe", "  x  ", "Ver-\nsi-\nche-\nrung", "-\n"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		n := Normalize(s)
		if !utf8.ValidString(n) {
			t.Fatalf("invalid UTF-8: %q", n)
		}
		if n != strings.TrimSpace(n) || strings.Contains(n, "  ") {
			t.Fatalf("whitespace not collapsed: %q", n)
		}
		for _, r := range n {
			if r != ' ' && unicode.IsSpace(r) || r == 0x00AD || r == 0x061C || r == 0x2060 || r == 0xFEFF || (r >= 0x200B && r <= 0x200F) || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
				t.Fatalf("forbidden rune %U in %q", r, n)
			}
		}
		if again := Normalize(n); again != n {
			t.Fatalf("not idempotent: %q -> %q", n, again)
		}
	})
}

func FuzzIBANs(f *testing.F) {
	for _, s := range validIBANs {
		f.Add("IBAN " + s + " end")
	}
	f.Add("OCR " + validIBANs[2] + "XYZ") // built at run time: no IBAN-like literal in the repo (I14)
	f.Fuzz(func(t *testing.T, s string) {
		got := IBANs(s)
		for i, iban := range got {
			if !ValidIBAN(iban) {
				t.Fatalf("invalid IBAN returned: %q", iban)
			}
			if i > 0 && got[i-1] >= iban {
				t.Fatalf("not sorted and unique: %v", got)
			}
		}
	})
}

// The own account of a document is its only own IBAN, and no other IBAN stands before it (§10.8, C212).
func TestOwnIBAN(t *testing.T) {
	a, b, other := validIBANs[0], validIBANs[1], validIBANs[2]
	accounts := map[string]string{a: "Anna", b: "Bruno"}
	for text, want := range map[string]string{
		"IBAN " + a: a,
		"IBAN " + a + "\nan " + other + "\nIBAN " + a: a,
		"IBAN " + other + "\nvon " + a:                "", // the other side of a transfer
		"IBAN " + a + "\nan " + b:                     "", // two own accounts
		"IBAN " + other:                               "",
		"no account":                                  "",
	} {
		if got := OwnIBAN(text, accounts); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}
