package journal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"unicode/utf8"
)

// ErrNotCanonicalizable is returned for values outside the JCS subset (SPEC §15.2):
// floats, integers with |n| >= 2^53, non-ASCII or empty object keys.
var ErrNotCanonicalizable = errors.New("value outside the JCS subset")

const maxSafeInt = 1<<53 - 1

// Canonicalize converts any JSON-marshalable Go value into its canonical (JCS subset) encoding.
func Canonicalize(v any) ([]byte, error) {
	g, err := toGeneric(v)
	if err != nil {
		return nil, err
	}
	return EncodeJCS(g)
}

// toGeneric round-trips v through encoding/json into nil/bool/string/json.Number/[]any/map[string]any.
func toGeneric(v any) (any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return decodeGeneric(raw)
}

func decodeGeneric(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var g any
	if err := dec.Decode(&g); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, errors.New("trailing data after JSON value")
	}
	return g, nil
}

// EncodeJCS encodes a generic JSON value (as produced by a UseNumber decoder) canonically:
// sorted keys, no insignificant whitespace, integers only, RFC 8785 string escaping.
func EncodeJCS(v any) ([]byte, error) {
	var b bytes.Buffer
	if err := encodeValue(&b, v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func encodeValue(b *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case string:
		writeString(b, x)
	case json.Number:
		n, err := strconv.ParseInt(string(x), 10, 64)
		if err != nil || n > maxSafeInt || n < -maxSafeInt {
			return fmt.Errorf("%w: number %s", ErrNotCanonicalizable, x)
		}
		b.WriteString(strconv.FormatInt(n, 10))
	case int:
		return encodeValue(b, json.Number(strconv.Itoa(x)))
	case int64:
		return encodeValue(b, json.Number(strconv.FormatInt(x, 10)))
	case []any:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := encodeValue(b, e); err != nil {
				return err
			}
		}
		b.WriteByte(']')
	case map[string]any:
		return encodeObject(b, x)
	default:
		return fmt.Errorf("%w: unsupported type %T", ErrNotCanonicalizable, v)
	}
	return nil
}

func encodeObject(b *bytes.Buffer, x map[string]any) error {
	keys := make([]string, 0, len(x))
	for k := range x {
		if err := checkKey(k); err != nil {
			return err
		}
		keys = append(keys, k)
	}
	sort.Strings(keys) // ASCII keys: byte order equals UTF-16 code unit order
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		writeString(b, k)
		b.WriteByte(':')
		if err := encodeValue(b, x[k]); err != nil {
			return err
		}
	}
	b.WriteByte('}')
	return nil
}

func checkKey(k string) error {
	if k == "" {
		return fmt.Errorf("%w: empty key", ErrNotCanonicalizable)
	}
	for i := 0; i < len(k); i++ {
		if k[i] < 0x20 || k[i] > 0x7e {
			return fmt.Errorf("%w: non-ASCII key %q", ErrNotCanonicalizable, k)
		}
	}
	return nil
}

// writeString escapes per RFC 8785 §3.2.2.2: only '"', '\\' and control characters are escaped;
// everything else (including '/', '<', U+2028) is emitted as UTF-8.
func writeString(b *bytes.Buffer, s string) {
	b.WriteByte('"')
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(b, `\u%04x`, r)
			} else {
				b.WriteRune(r) // invalid UTF-8 becomes U+FFFD
			}
		}
	}
	b.WriteByte('"')
}
