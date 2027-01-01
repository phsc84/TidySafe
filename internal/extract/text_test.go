package extract

import (
	"fmt"
	"regexp"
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

// A text ends with a whole word: the beginning of one is another word, a number or a date cut off another one
// (§9.4, C251).
func TestTextEndsWithAWholeWord(t *testing.T) {
	const text = "Filiale Musterhausen 05.06.2013"
	for n, want := range map[int]string{
		7: "Filiale", 8: "Filiale", 14: "Filiale", 19: "Filiale", 20: "Filiale Musterhausen", 21: "Filiale Musterhausen",
		29: "Filiale Musterhausen", 31: text, 5: "Filia", // one word only: nothing else is left
	} {
		if got := TextHead(text, n); got != want {
			t.Errorf("TextHead(%d) = %q, want %q", n, got, want)
		}
	}
	word := strings.Repeat("ä", 50) + " "
	long := strings.Repeat(word, MaxTextBytes/len(word)+1)
	got := atMost(long)
	if len(got) > MaxTextBytes || len(got) < MaxTextBytes-len(word) || !strings.HasSuffix(got, " "+strings.TrimSpace(word)) {
		t.Errorf("atMost: %d bytes, ends with %q", len(got), got[len(got)-20:])
	}
	if got := atMost("x" + strings.Repeat("ä", MaxTextBytes)); !utf8.ValidString(got) || len(got) > MaxTextBytes || len(got) < MaxTextBytes-1 {
		t.Errorf("one endless word: %d bytes", len(got))
	}
	if got := atMost(text); got != text {
		t.Errorf("a short text: %q", got)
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

// madeIBAN is a valid IBAN with invented digits. It is made here because the repository holds no others (I14).
func madeIBAN(t *testing.T, country, rest string) string {
	t.Helper()
	for n := 2; n < 99; n++ {
		if s := fmt.Sprintf("%s%02d%s", country, n, rest); ValidIBAN(s) {
			return s
		}
	}
	t.Fatalf("no check digits for %s", country)
	return ""
}

// An IBAN does not end where the pattern does (§9.5, C248): the words after it are not part of it, also in
// countries whose IBAN has only groups of four, and they can be the next IBAN.
func TestIBANsBeforeWords(t *testing.T) {
	spaced := func(s string) string {
		return strings.TrimSpace(regexp.MustCompile(`.{4}`).ReplaceAllString(s, "$0 "))
	}
	be, lu := madeIBAN(t, "BE", "999900000001"), madeIBAN(t, "LU", "9999000000000001")
	at, fr := madeIBAN(t, "AT", "9999900000000001"), madeIBAN(t, "FR", "99999000000000000000001")
	other := madeIBAN(t, "ZZ", "9999000000000001") // a country that is not in the registry
	own := validIBANs[0]
	accounts := map[string]string{own: "Anna", validIBANs[1]: "Bruno"}
	for name, c := range map[string]struct {
		text string
		ibans,
		own string
	}{
		"Belgium":                 {"IBAN " + spaced(be) + " BIC ABCDBEBB von " + own, be + " " + own, ""},
		"Luxembourg":              {"IBAN " + spaced(lu) + " Konto EUR an " + own, lu + " " + own, ""},
		"Luxembourg, no spaces":   {"IBAN " + lu + " Konto EUR an " + own, lu + " " + own, ""},
		"France":                  {"IBAN " + spaced(fr) + " Saldo an " + own, fr + " " + own, ""},
		"not in the registry":     {"IBAN " + spaced(other) + " Konto EUR an " + own, other + " " + own, ""},
		"Austria, then an own":    {spaced(at) + " " + spaced(own), at + " " + own, ""},
		"two own accounts":        {spaced(own) + " " + spaced(validIBANs[1]), own + " " + validIBANs[1], ""},
		"a number before the own": {"Nr. AB12 3456 7890 " + spaced(own), own, own},
		"the own, then words":     {spaced(own) + " Konto EUR an " + spaced(lu) + " Saldo", own + " " + lu, own},
	} {
		if got := strings.Join(ibansInOrder(c.text), " "); got != c.ibans {
			t.Errorf("%s: %s, want %s", name, got, c.ibans)
		}
		if got := OwnIBAN(c.text, accounts); got != c.own {
			t.Errorf("%s: own account %q, want %q", name, got, c.own)
		}
	}
}
