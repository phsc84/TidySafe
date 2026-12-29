package naming

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitize(t *testing.T) {
	tests := []struct {
		in, want string
		err      error
	}{
		{"Musterwerk Energie AG", "Musterwerk-Energie-AG", nil},
		{"  --Müller & Söhne--  ", "Müller-Söhne", nil},
		{"Mu\u0308ller", "Müller", nil}, // NFD input is composed first
		{"a/../b", "a-b", nil},
		{"Zürich 2026", "Zürich-2026", nil},
		{"Privat", "Privat", nil},
		{"\u202eevil\u202c", "evil", nil}, // bidi controls are not letters
		{"___", "", ErrInvalidIssuer},
		{"", "", ErrInvalidIssuer},
		{"a\xf7\u0374", "a-\u02b9", nil}, // NFC also for a last character after a byte that is not UTF-8 (C203)
		{strings.Repeat("ä", 50), strings.Repeat("ä", 40), nil},
	}
	for _, tc := range tests {
		got, err := Sanitize(tc.in)
		if !errors.Is(err, tc.err) || got != tc.want {
			t.Errorf("Sanitize(%q) = %q, %v; want %q, %v", tc.in, got, err, tc.want, tc.err)
		}
	}
}

func FuzzSanitize(f *testing.F) {
	for _, s := range []string{"Musterwerk Energie AG", "a/b\\c", "..", "\u202e", "ä\u0301"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got, err := Sanitize(s)
		if err != nil {
			return
		}
		if utf8.RuneCountInString(got) > MaxSanitizedRunes {
			t.Fatalf("too long: %q", got)
		}
		if strings.ContainsAny(got, "/\\.:\x00 ") || strings.HasPrefix(got, "-") {
			t.Fatalf("unsafe result %q", got)
		}
		if again, err := Sanitize(got); err != nil || again != got {
			t.Fatalf("not idempotent: %q -> %q (%v)", got, again, err)
		}
	})
}
