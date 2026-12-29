// Package naming builds archive directories and file names (SPEC §11). It is pure (§5.1):
// everything it needs is passed in; it never touches the filesystem or the clock.
package naming

import (
	"errors"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// MaxSanitizedRunes is the length limit of a sanitized value (§11, step 4).
const MaxSanitizedRunes = 40

// ErrInvalidIssuer is returned when sanitizing leaves nothing (reason invalid_issuer, §11).
var ErrInvalidIssuer = errors.New("naming: invalid_issuer")

// Sanitize implements the sanitizer of §11:
//  1. invalid UTF-8 becomes U+FFFD, then NFC;
//  2. every rune that is not a letter or a number becomes "-";
//  3. runs of "-" collapse to one, leading and trailing "-" are trimmed;
//  4. the result is truncated to 40 runes, and a "-" left at the end by the cut is trimmed.
//
// An empty result returns ErrInvalidIssuer.
func Sanitize(s string) (string, error) {
	s = norm.NFC.String(strings.ToValidUTF8(s, "\uFFFD")) // norm leaves a last character after an invalid byte as it is
	var b strings.Builder
	dash := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			b.WriteRune(r)
			dash = false
			continue
		}
		if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if n := 0; len(out) > MaxSanitizedRunes {
		for i := range out {
			if n == MaxSanitizedRunes {
				out = strings.TrimRight(out[:i], "-") // a cut may end on "-" (§11 step 4)
				break
			}
			n++
		}
	}
	if out == "" {
		return "", ErrInvalidIssuer
	}
	return out, nil
}
