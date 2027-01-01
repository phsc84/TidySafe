package extract

import (
	"bytes"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// FileType is a supported document type (§5.3, §9.3).
type FileType string

const (
	TypePDF  FileType = "pdf"
	TypeJPEG FileType = "jpeg"
	TypePNG  FileType = "png"
	TypeTIFF FileType = "tiff"
	TypeHEIC FileType = "heic"
)

// Ext is the extension used for archived files of this type (§11).
func (t FileType) Ext() string {
	switch t {
	case TypeJPEG:
		return "jpg"
	case TypeTIFF:
		return "tif"
	}
	return string(t)
}

// DetectType identifies a file by its first bytes (§9.3). It returns "" for anything else.
// head should hold at least the first 16 bytes.
func DetectType(head []byte) FileType {
	switch {
	case bytes.HasPrefix(head, []byte("%PDF-")):
		return TypePDF
	case bytes.HasPrefix(head, []byte{0xFF, 0xD8, 0xFF}):
		return TypeJPEG
	case bytes.HasPrefix(head, []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}):
		return TypePNG
	case bytes.HasPrefix(head, []byte{'I', 'I', 0x2A, 0x00}), bytes.HasPrefix(head, []byte{'M', 'M', 0x00, 0x2A}):
		return TypeTIFF
	case len(head) >= 12 && string(head[4:8]) == "ftyp":
		switch string(head[8:12]) {
		case "heic", "heix", "mif1", "msf1":
			return TypeHEIC
		}
	}
	return ""
}

var extTypes = map[string]FileType{
	"pdf": TypePDF, "jpg": TypeJPEG, "jpeg": TypeJPEG, "png": TypePNG,
	"tif": TypeTIFF, "tiff": TypeTIFF, "heic": TypeHEIC,
}

// ExtensionMatches reports whether name's extension (case-insensitive, with the aliases
// jpg/jpeg and tif/tiff) belongs to t (§9.3: otherwise unsupported_type).
func ExtensionMatches(name string, t FileType) bool {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	return t != "" && extTypes[ext] == t
}

// Normalize is N(s) of §9.4:
//  1. invalid UTF-8 becomes U+FFFD, then NFC;
//  2. soft hyphen, zero-width characters, bidi marks, word joiner and BOM are removed (C28),
//     bidi controls become spaces;
//  3. a letter, "-", newline and a lowercase letter are joined (hyphenation at line ends);
//  4. Unicode whitespace collapses to single spaces; the result is trimmed.
func Normalize(s string) string {
	s = norm.NFC.String(strings.ToValidUTF8(s, "\uFFFD"))
	rs := make([]rune, 0, len(s))
	for _, r := range s {
		switch {
		case r == 0x00AD, r == 0x061C, r >= 0x200B && r <= 0x200F, r == 0x2060, r == 0xFEFF:
			continue
		case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
			r = ' '
		}
		rs = append(rs, r)
	}
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		// Step 3: join "Rech-\nnung" → "Rechnung" (the rune before must be a letter).
		if r == '-' && i+2 < len(rs) && rs[i+1] == '\n' && i > 0 && unicode.IsLetter(rs[i-1]) && unicode.IsLower(rs[i+2]) {
			i++ // skip "-" and "\n"
			continue
		}
		if unicode.IsSpace(r) {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

// TextHead returns the beginning of a normalized text (§9.4 text_head): n runes, without a word that would be cut.
func TextHead(normalized string, n int) string {
	if utf8.RuneCountInString(normalized) <= n {
		return normalized
	}
	i := 0
	for pos := range normalized {
		if i == n {
			return wholeWords(normalized, pos)
		}
		i++
	}
	return normalized
}

// atMost limits a normalized text to MaxTextBytes.
func atMost(text string) string {
	if len(text) <= MaxTextBytes {
		return text
	}
	return strings.ToValidUTF8(wholeWords(text, MaxTextBytes), "")
}

// wholeWords is the text up to end, which is before its last byte. A word that goes on there is left out, because its
// beginning is another one: "Musterhausen" would show the sender "Muster" (C251).
func wholeWords(text string, end int) string {
	if text[end] != ' ' {
		if space := strings.LastIndexByte(text[:end], ' '); space > 0 {
			return text[:space]
		}
	}
	return text[:end]
}

// The candidates of §9.5 in the uppercased text: where one starts, and how far it can go from there.
var (
	ibanStartRE     = regexp.MustCompile(`[A-Z]{2}\d{2}`)
	ibanCandidateRE = regexp.MustCompile(`^[A-Z]{2}\d{2}(?: ?[A-Z0-9]{4}){2,7}(?: ?[A-Z0-9]{1,4})?`)
)

// IBANs finds the valid IBANs in a text (§9.5): candidates on the uppercased text, spaces
// removed, country length and mod-97 checked; sorted and unique. A candidate that runs into the following
// words ends where the IBAN does (ibanAt).
func IBANs(text string) []string {
	out := ibansInOrder(text)
	sort.Strings(out)
	return out
}

// OwnIBAN is the own account a document belongs to (§10.8): the only IBAN of accounts in the text, with no
// other IBAN before it. After another one it is the other side of a transfer: the statement is then of an
// account that is not in the policy (C212). "" if there is none, or not clearly one.
func OwnIBAN(text string, accounts map[string]string) string {
	return FindAccount(text, accounts).Own
}

// Why there is no own account.
type Why int

const (
	WhyNoIBAN  Why = iota + 1 // the text has no IBAN
	WhyForeign                // none of an own account
	WhySeveral                // several own accounts
	WhySecond                 // another IBAN stands before the own one
)

// Account is the own account of a document, or why it is not clear.
type Account struct {
	Own   string // "" if Why says something
	Why   Why
	Asked []string // the IBANs in question, in the order of the text
}

// FindAccount is OwnIBAN with its reason.
func FindAccount(text string, accounts map[string]string) Account {
	all := ibansInOrder(text)
	var own []string
	for _, iban := range all {
		if _, mine := accounts[iban]; mine {
			own = append(own, iban)
		}
	}
	switch {
	case len(all) == 0:
		return Account{Why: WhyNoIBAN}
	case len(own) == 0:
		return Account{Why: WhyForeign}
	case len(own) > 1:
		return Account{Why: WhySeveral, Asked: own}
	case all[0] != own[0]:
		return Account{Why: WhySecond, Asked: []string{all[0], own[0]}}
	}
	return Account{Own: own[0]}
}

// ibansInOrder are the valid IBANs of a text, each once, in the order they stand in it.
func ibansInOrder(text string) []string {
	seen, out := map[string]bool{}, []string{}
	for _, p := range IBANPlaces(strings.ToUpper(text)) {
		if !seen[p.IBAN] {
			seen[p.IBAN] = true
			out = append(out, p.IBAN)
		}
	}
	return out
}

// IBANPlace is an IBAN and the bytes it takes in a text.
type IBANPlace struct {
	IBAN       string
	Start, End int
}

// IBANPlaces finds every place of a valid IBAN in a text in capital letters.
func IBANPlaces(upper string) []IBANPlace {
	var out []IBANPlace
	for at := 0; ; {
		m := ibanStartRE.FindStringIndex(upper[at:])
		if m == nil {
			return out
		}
		start := at + m[0]
		at = start + 1
		if start > 0 && ibanChar(upper[start-1]) {
			continue // inside a word or number
		}
		if iban, n := ibanAt(upper[start:]); n > 0 {
			out = append(out, IBANPlace{iban, start, start + n})
			at = start + n // what follows can be the next one (C248)
		}
	}
}

// ibanAt reads the IBAN at the beginning of s and the length it has there, 0 if there is none. The pattern also
// takes words that follow the IBAN. It ends after the length of its country, or, if that is not known, at the
// end of the last word that makes it valid.
func ibanAt(s string) (iban string, n int) {
	c := ibanCandidateRE.FindString(s)
	if c == "" {
		return "", 0
	}
	want, known := ibanLengths[c[:2]]
	for end := len(c); end > 0; end-- {
		wordEnd := c[end-1] != ' ' && (end == len(s) || !ibanChar(s[end]))
		if !known && !wordEnd {
			continue
		}
		iban = strings.ReplaceAll(c[:end], " ", "")
		if (!known || len(iban) == want) && ValidIBAN(iban) {
			return iban, end
		}
	}
	return "", 0
}

func ibanChar(b byte) bool { return b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' }
