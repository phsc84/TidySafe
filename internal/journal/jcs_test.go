package journal

import (
	"encoding/json"
	"errors"
	"testing"
	"unicode/utf8"
)

func TestJCSStringEscaping(t *testing.T) {
	// RFC 8785 §3.2.2.2: only '"', '\\' and C0 controls are escaped; others stay literal.
	cases := map[string]string{
		"a\"b\\c":      `"a\"b\\c"`,
		"\b\f\n\r\t":   `"\b\f\n\r\t"`,
		"\x00\x01\x1f": `"\u0000\u0001\u001f"`,
		"\x7f":         "\"\x7f\"",
		"</script>&":   `"</script>&"`,
		"\u2028€😀":     "\"\u2028€😀\"",
		"Zürich":       `"Zürich"`,
	}
	for in, want := range cases {
		got, err := EncodeJCS(in)
		if err != nil || string(got) != want {
			t.Errorf("EncodeJCS(%q) = %s, %v; want %s", in, got, err, want)
		}
	}
}

func TestJCSObjectOrderAndNumbers(t *testing.T) {
	got, err := Canonicalize(map[string]any{"b": 1, "a": []any{true, nil, "x"}, "c": map[string]any{"z": -0, "y": int64(9007199254740991)}})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"a":[true,null,"x"],"b":1,"c":{"y":9007199254740991,"z":0}}`
	if string(got) != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
	for _, bad := range []any{
		map[string]any{"f": 1.5},
		map[string]any{"big": int64(9007199254740992)},
		map[string]any{"ö": 1},
		map[string]any{"": 1},
	} {
		if _, err := Canonicalize(bad); !errors.Is(err, ErrNotCanonicalizable) {
			t.Errorf("Canonicalize(%v): %v", bad, err)
		}
	}
}

func FuzzJCSRoundTrip(f *testing.F) {
	for _, s := range []string{"", "a", "\x00", "ü\"\\", "\u2028", "\xff"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		enc, err := Canonicalize(map[string]any{"s": s, "n": len(s)})
		if err != nil {
			t.Fatal(err)
		}
		if !utf8.Valid(enc) {
			t.Fatalf("invalid UTF-8: %q", enc)
		}
		g, err := decodeGeneric(enc)
		if err != nil {
			t.Fatalf("re-decode %q: %v", enc, err)
		}
		again, err := EncodeJCS(g)
		if err != nil || string(again) != string(enc) {
			t.Fatalf("not idempotent: %q vs %q", enc, again)
		}
		var back struct{ S string }
		if err := json.Unmarshal(enc, &back); err != nil {
			t.Fatal(err)
		}
		if utf8.ValidString(s) && back.S != s {
			t.Fatalf("round trip %q -> %q", s, back.S)
		}
	})
}
