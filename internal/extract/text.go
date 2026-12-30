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

// TextHead returns the first n runes of a normalized text (§9.4 text_head).
func TextHead(normalized string, n int) string {
	if utf8.RuneCountInString(normalized) <= n {
		return normalized
	}
	i := 0
	for pos := range normalized {
		if i == n {
			return normalized[:pos]
		}
		i++
	}
	return normalized
}

// ibanCandidateRE is the candidate pattern of §9.5, applied to the uppercased text.
var ibanCandidateRE = regexp.MustCompile(`(?:^|[^A-Z0-9])([A-Z]{2}\d{2}(?: ?[A-Z0-9]{4}){2,7}(?: ?[A-Z0-9]{1,4})?)`)

// IBANs finds the valid IBANs in a text (§9.5): candidates on the uppercased text, spaces
// removed, country length and mod-97 checked; sorted and unique. If a candidate of a country with
// a fixed length runs into following characters (OCR), its prefix of that length is tried.
func IBANs(text string) []string {
	out := ibansInOrder(text)
	sort.Strings(out)
	return out
}

// OwnIBAN is the own account a document belongs to (§10.8): the only IBAN of accounts in the text, with no
// other IBAN before it. After another one it is the other side of a transfer: the statement is then of an
// account that is not in the policy (C212). "" if there is none, or not clearly one.
func OwnIBAN(text string, accounts map[string]string) string {
	own := ""
	for n, iban := range ibansInOrder(text) {
		switch _, mine := accounts[iban]; {
		case mine && n > 0:
			return ""
		case mine:
			own = iban
		}
	}
	return own
}

// ibansInOrder are the valid IBANs of a text, each once, in the order they stand in it.
func ibansInOrder(text string) []string {
	upper := strings.ToUpper(text)
	seen, out := map[string]bool{}, []string{}
	add := func(iban string) {
		if !seen[iban] {
			seen[iban] = true
			out = append(out, iban)
		}
	}
	for _, m := range ibanCandidateRE.FindAllStringSubmatch(upper, -1) {
		c := strings.ReplaceAll(m[1], " ", "")
		switch {
		case ValidIBAN(c):
			add(c)
		case len(c) > 4:
			if n, ok := ibanLengths[c[:2]]; ok && len(c) > n && ValidIBAN(c[:n]) {
				add(c[:n])
			}
		}
	}
	return out
}
