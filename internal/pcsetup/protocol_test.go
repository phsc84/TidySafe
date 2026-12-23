package pcsetup

import (
	"reflect"
	"strings"
	"testing"
	"unicode"
)

const nonce = "0123456789abcdef0123456789abcdef"

func parseAll(parts ...string) ([]Event, *Parser) {
	p := NewParser(nonce)
	var ev []Event
	for _, s := range parts {
		ev = append(ev, p.Write([]byte(s))...)
	}
	return append(ev, p.Close()...), p
}

func TestProtocol(t *testing.T) {
	at := "@" + nonce + "\t"
	in := "raw \x1b[1mbold\x1b[0m\r\n" +
		"\n" + at + "hello\t1\n" + at + "plan\tnew\tMode: dry run\r\n" +
		at + "ask\tconfirm\n" + at + "step\tprepare\n" + at + "ok\tdone \x07well\n" + at + "info\t3.1 GB downloaded\n" +
		at + "warn\tcareful\n" + at + "future\tthing\n" + at + "plan\tnew\n" + // unknown, and one with a missing field
		"@ffffffffffffffffffffffffffffffff\tdone\tlive\tyes\n" + "@done\tlive\tyes\n" + // imitated
		"  10%\r  20%\r 100%\n" + at + "stop\tyes\tthe reason"
	want := []Event{
		{EventHello, []string{"1"}}, {EventPlan, []string{"new", "Mode: dry run"}}, {EventAsk, []string{"confirm"}},
		{EventStep, []string{"prepare"}}, {EventOK, []string{"done well"}}, {EventInfo, []string{"3.1 GB downloaded"}},
		{EventWarn, []string{"careful"}}, {EventStop, []string{"yes", "the reason"}},
	}
	got, p := parseAll(in)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("events:\n%q\nwant\n%q", got, want)
	}
	d := p.Details()
	for _, s := range []string{"raw bold\n", "== Prepare the Mac\n", "  ok: done well\n", "  WARNING: careful\n", " 100%\n", "STOPPED: the reason\n", "@ffff"} {
		if !strings.Contains(d, s) {
			t.Errorf("details lack %q:\n%s", s, d)
		}
	}
	if strings.Contains(d, nonce) || strings.Contains(d, "10%\n") || strings.ContainsRune(d, 0x1b) {
		t.Errorf("details: %q", d)
	}
	// Split at every byte.
	for i := range in {
		if again, q := parseAll(in[:i], in[i:]); !reflect.DeepEqual(again, want) || q.Details() != d {
			t.Fatalf("split at %d: %q", i, again)
		}
	}
}

func TestProtocolLimits(t *testing.T) {
	at := "@" + nonce + "\t"
	long := strings.Repeat("x", 3*maxLine)
	ev, p := parseAll(at+"ok\t"+long+"\n", long+"\n", at+"ok\tshort\n")
	if len(ev) != 1 || ev[0].Fields[0] != "short" {
		t.Errorf("an overlong line became an event: %d", len(ev))
	}
	for _, l := range strings.Split(p.Details(), "\n") {
		if len(l) > maxLine {
			t.Errorf("a line of %d bytes in the details", len(l))
		}
	}
	p = NewParser(nonce)
	for range maxDetails / 1000 * 2 {
		p.Write([]byte(strings.Repeat("y", 999) + "\n"))
	}
	p.Write([]byte("the end\n"))
	if d := p.Details(); len(d) > maxDetails+100 || !strings.HasSuffix(d, "the end\n") || !strings.HasPrefix(d, "(earlier") {
		t.Errorf("details: %d bytes", len(d))
	}
}

func TestCleanText(t *testing.T) {
	for in, want := range map[string]string{
		"a\u202eb\u2066c": "abc", "Zürich – 10 €": "Zürich – 10 €", "\x1b]0;title\x07x": "x", "\x1b]8;;u\x1b\\y": "y",
		"\x1b": "", "\x1b[": "", "\x1b(B": "B", "a\tb": "a b", "\xff": "\ufffd", "a\u2028b": "ab",
	} {
		if got := CleanText(in); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}

func FuzzProtocol(f *testing.F) {
	f.Add("@"+nonce+"\tstep\tprepare\n", 3)
	f.Add("\x1b[1m@"+nonce+"\tok\n\r\r", 5)
	f.Fuzz(func(t *testing.T, s string, at int) {
		whole, p := parseAll(s)
		if at < 0 || at > len(s) {
			at = len(s) / 2
		}
		parts, q := parseAll(s[:at], s[at:])
		if !reflect.DeepEqual(whole, parts) || p.Details() != q.Details() {
			t.Fatal("the split changes the result")
		}
		for _, e := range whole {
			if len(e.Fields) < fieldsOf[e.Kind] || fieldsOf[e.Kind] == 0 {
				t.Fatalf("event %q", e)
			}
			for _, x := range e.Fields {
				if strings.ContainsFunc(x, func(r rune) bool { return unicode.IsControl(r) || isBidi(r) }) {
					t.Fatalf("field %q", x)
				}
			}
		}
	})
}
