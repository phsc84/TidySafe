package naming

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/phsc84/tidysafe/internal/dates"
)

// Limits of §11.
const (
	MaxBaseBytes       = 110 // archive name without ".ext", suffix included
	MaxReviewNameBytes = 120 // review and duplicates names, extension included
)

var (
	// ErrNameTooLong: the name exceeds 110 bytes even with the issuer shortened to one rune.
	ErrNameTooLong = errors.New("naming: name too long")
	// ErrBadName: a rendered folder or name is not a safe path segment (/, NUL, ".", "..",
	// leading dot, empty segment). Templates are checked by config; this is the last line (I3).
	ErrBadName = errors.New("naming: unsafe folder or file name")
	// ErrNoPayment: the template names the payment method and it is not known (C44).
	ErrNoPayment = errors.New("naming: payment method missing")
	// ErrPlaceholder: a template uses a placeholder that is unknown or not allowed there.
	ErrPlaceholder = errors.New("naming: unknown placeholder")
)

var placeholderRE = regexp.MustCompile(`\{[^{}]*\}`)

// Params are the inputs of one archive target (§11).
type Params struct {
	DirTemplate  string            // categories.<id>.dir, e.g. "Rechnungen/{year}"
	NameTemplate string            // name_templates.<category.template>
	Category     string            // category ID
	Label        string            // category label (passes the sanitizer unchanged, §7.1)
	Issuer       string            // issuer label from the proposal
	Date         dates.Date        // document date
	Year         int               // {year} of the folder if it is not that of the date (C58); 0 = the date's
	IBANs        []string          // IBANs of the document (normalized)
	Accounts     map[string]string // policy.accounts: IBAN → label
	Payment      string            // payment method of an invoice ({payment}, C44)
	Ext          string            // pdf, jpg, png, tif, heic (§11)
	Note         string            // free suffix of the user, e.g. "bezahlt-CHF-99.00" (§11.1, C48)
	Suffix       string            // "" or "_2" … "_99" (collisions, M2)
}

// Target returns the folder (relative to archive_root, "/"-separated) and the file name.
func Target(p Params) (dir, name string, err error) {
	in := dirValues(p.Date)
	if p.Year != 0 {
		in["{year}"] = fmt.Sprintf("%04d", p.Year)
	}
	dir, err = Render(p.DirTemplate, in)
	if err != nil {
		return "", "", err
	}
	for _, seg := range strings.Split(dir, "/") {
		if err := checkSegment(seg); err != nil {
			return "", "", fmt.Errorf("%w: folder %q", err, dir)
		}
	}
	issuer, err := Sanitize(p.Issuer)
	if err != nil {
		return "", "", err
	}
	if p.Payment == "" && strings.Contains(p.NameTemplate, "{payment}") {
		return "", "", ErrNoPayment
	}
	vals := nameValues(p, issuer)
	// Shorten the issuer until the base name fits (§11).
	for {
		base, err := Render(p.NameTemplate, vals)
		if err != nil {
			return "", "", err
		}
		if p.Note != "" {
			base += "_" + p.Note
		}
		base += p.Suffix
		if len(base) <= MaxBaseBytes {
			name = base + "." + p.Ext
			break
		}
		r := []rune(vals["{issuer}"])
		if len(r) <= 1 || !strings.Contains(p.NameTemplate, "{issuer}") {
			return "", "", fmt.Errorf("%w: %d bytes", ErrNameTooLong, len(base))
		}
		vals["{issuer}"] = strings.TrimRight(string(r[:len(r)-1]), "-")
	}
	if err := checkSegment(name); err != nil {
		return "", "", fmt.Errorf("%w: name %q", err, name)
	}
	return dir, name, nil
}

func dirValues(d dates.Date) map[string]string {
	return map[string]string{"{year}": fmt.Sprintf("%04d", d.Y), "{month}": fmt.Sprintf("%02d", d.M)}
}

func nameValues(p Params, issuer string) map[string]string {
	v := dirValues(p.Date)
	v["{date}"] = p.Date.String()
	v["{issuer}"] = issuer
	v["{sender}"] = strings.TrimSpace(norm.NFC.String(p.Issuer)) // as written; the segment is checked below
	v["{payment}"] = p.Payment
	v["{category}"] = p.Category
	v["{label}"] = p.Label
	v["{account?}"] = AccountPart(p.IBANs, p.Accounts)
	return v
}

// AccountPart is "_" + sanitize(label) if exactly one IBAN of the document is an own account
// (policy.accounts), else "" (§11).
func AccountPart(ibans []string, accounts map[string]string) string {
	label, n := "", 0
	for _, i := range ibans {
		if l, ok := accounts[i]; ok {
			label, n = l, n+1
		}
	}
	if n != 1 {
		return ""
	}
	s, err := Sanitize(label)
	if err != nil {
		return ""
	}
	return "_" + s
}

// Render replaces the placeholders of a template with values; an unknown placeholder is an error.
func Render(tpl string, values map[string]string) (string, error) {
	var bad error
	out := placeholderRE.ReplaceAllStringFunc(tpl, func(ph string) string {
		v, ok := values[ph]
		if !ok && bad == nil {
			bad = fmt.Errorf("%w: %s", ErrPlaceholder, ph)
		}
		return v
	})
	if bad != nil {
		return "", bad
	}
	return out, nil
}

// checkSegment refuses anything that is not a single, visible path segment.
func checkSegment(s string) error {
	if s == "" || s == "." || s == ".." || strings.HasPrefix(s, ".") || strings.ContainsAny(s, "/\x00") || !utf8.ValidString(s) {
		return ErrBadName
	}
	return nil
}

// ReviewName is the name in review/ and duplicates/ (§11): file_id[:12] + "_" +
// sanitize(stem(original)) + "." + ext, at most 120 bytes (the stem is shortened). If the stem
// sanitizes to nothing, the name is file_id[:12] + "." + ext.
func ReviewName(fileID, original, ext string) string {
	prefix := fileID
	if len(prefix) > 12 {
		prefix = prefix[:12]
	}
	stem := strings.TrimSuffix(path.Base(strings.ReplaceAll(original, "\\", "/")), path.Ext(original))
	s, err := Sanitize(stem)
	if err != nil {
		return prefix + "." + ext
	}
	room := MaxReviewNameBytes - len(prefix) - 1 - 1 - len(ext)
	for len(s) > room {
		r := []rune(s)
		s = strings.TrimRight(string(r[:len(r)-1]), "-")
	}
	if s == "" {
		return prefix + "." + ext
	}
	return prefix + "_" + s + "." + ext
}
