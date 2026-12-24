package journal

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/clock"
)

// records are n chained records, one second apart.
func records(t *testing.T, n int) []Record {
	t.Helper()
	var out []Record
	prev := ""
	for i := range n {
		r, err := NewRecord(Event{Event: "run_started", Actor: ActorDaemon, Data: map[string]any{"n": i}}, int64(i+1), t0.Add(time.Duration(i)*time.Second), prev)
		if err != nil {
			t.Fatal(err)
		}
		prev = r.Hash
		out = append(out, r)
	}
	return out
}

func line(t *testing.T, r Record) string {
	t.Helper()
	b, err := encodeLine(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// forged is the line of r after change, with the right hash for its new content, as somebody would write it
// who knows how the journal works.
func forged(t *testing.T, r Record, change func(m map[string]any)) string {
	t.Helper()
	g, err := decodeGeneric([]byte(line(t, r)))
	if err != nil {
		t.Fatal(err)
	}
	m := g.(map[string]any)
	hash := m["hash"]
	change(m)
	if m["hash"] == hash {
		delete(m, "hash")
		b, err := EncodeJCS(m)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b)
		m["hash"] = hex.EncodeToString(sum[:])
	}
	b, err := EncodeJCS(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

func writeMonth(t *testing.T, name string, lines ...string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.Join(lines, "")), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestDamagedLines: whatever is wrong with a line, reading and verifying stop there and say so.
func TestDamagedLines(t *testing.T) {
	r := records(t, 4)
	set := func(k string, v any) func(map[string]any) { return func(m map[string]any) { m[k] = v } }
	whole := line(t, r[1])
	for _, c := range []struct{ line, want string }{
		{"hello\n", "not JSON"},
		{strings.TrimSuffix(whole, "\n") + "{}\n", "not JSON"},
		{" " + whole, "not in canonical form"},
		{"0.5\n", "outside the JCS subset"},
		{"[]\n", "not an object"},
		{"{}\n", "unexpected set of fields"},
		{forged(t, r[1], func(m map[string]any) { delete(m, "ts"); m["when"] = "now" }), `missing field "ts"`},
		{forged(t, r[1], set("seq", "2")), "decode"},
		{forged(t, r[1], set("v", 2)), "invalid header fields"},
		{forged(t, r[1], set("seq", 0)), "invalid header fields"},
		{forged(t, r[1], set("prev_hash", "ab")), "invalid header fields"},
		{forged(t, r[1], set("hash", "ab")), "invalid header fields"},
		{forged(t, r[1], set("ts", "2026-12-03 06:00")), "invalid ts"},
		{forged(t, r[1], set("data", nil)), "data must be an object"},
		{strings.Replace(whole, `"n":1`, `"n":7`, 1), "hash mismatch"},
	} {
		dir := writeMonth(t, "2026-12.jsonl", line(t, r[0]), c.line, line(t, r[2]))
		seen := 0
		err := Replay(dir, 0, func(Record) error { seen++; return nil })
		if !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "line 2") || seen != 0 {
			t.Errorf("Replay of %q: %d records, %v; want %s", c.line, seen, err, c.want)
		}
		var ve *VerifyError
		if _, err := Verify(dir, "", nil); !errors.As(err, &ve) || !strings.Contains(ve.Error(), "verification failed: ") || !strings.Contains(ve.Reason, c.want) {
			t.Errorf("Verify of %q: %v; want %s", c.line, err, c.want)
		}
		if _, err := Find(dir, 3); !errors.Is(err, ErrCorrupt) {
			t.Errorf("Find behind %q: %v", c.line, err)
		}
	}
}

// TestDamagedChain: every line is right for itself, but they do not belong together.
func TestDamagedChain(t *testing.T) {
	r := records(t, 4)
	l := func(i int) string { return line(t, r[i]) }
	november, err := NewRecord(Event{Event: "run_started", Actor: ActorDaemon}, 1, time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name           string
		lines          []string
		replay, verify string
		seq            string // the record Verify names
	}{
		{"whole", []string{l(0), l(1), l(2)}, "", "", ""},
		{"one is missing", []string{l(0), l(2), l(3)}, "chain break at seq 3", "seq gap after 1", "seq 3"},
		{"one is there twice", []string{l(0), l(1), l(1)}, "chain break at seq 2", "seq gap after 2", "seq 2"},
		{"the first is missing", []string{l(1), l(2)}, "journal starts at seq 2", "does not start at seq 1", "seq 2"},
		{"the first has a predecessor", []string{forged(t, r[0], func(m map[string]any) { m["prev_hash"] = r[3].Hash })}, "does not start at genesis", "genesis", "seq 1"},
		{"one was rewritten", []string{l(0), forged(t, r[1], func(m map[string]any) { m["actor"] = "user" }), l(2)}, "chain break at seq 3", "prev_hash does not match", "seq 3"},
		{"the end is torn", []string{l(0), strings.TrimSuffix(l(1), "\n")}, "no newline", "no newline", ""},
		{"wrong month", []string{line(t, november)}, "", "wrong monthly file", "seq 1"},
	} {
		dir := writeMonth(t, "2026-12.jsonl", c.lines...)
		err := Replay(dir, 0, func(Record) error { return nil })
		if (err == nil) != (c.replay == "") || err != nil && (!errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), c.replay)) {
			t.Errorf("%s: Replay: %v", c.name, err)
		}
		_, err = Verify(dir, "", nil)
		if (err == nil) != (c.verify == "") || err != nil && (!strings.Contains(err.Error(), c.verify) || !strings.Contains(err.Error(), c.seq)) {
			t.Errorf("%s: Verify: %v", c.name, err)
		}
	}
}

func TestReplay(t *testing.T) {
	r := records(t, 5)
	dir := writeMonth(t, "2026-12.jsonl", line(t, r[0]), line(t, r[1]), line(t, r[2]), line(t, r[3]), line(t, r[4]))
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("not a journal"), 0o600); err != nil {
		t.Fatal(err)
	}
	var got []int64
	if err := Replay(dir, 3, func(r Record) error { got = append(got, r.Seq); return nil }); err != nil || len(got) != 2 || got[0] != 4 || got[1] != 5 {
		t.Errorf("records after 3: %v, %v", got, err)
	}
	full := errors.New("full")
	calls := 0
	if err := Replay(dir, 0, func(Record) error { calls++; return full }); !errors.Is(err, full) || calls != 1 {
		t.Errorf("an error of the reader ends the replay: %v after %d", err, calls)
	}
	none := filepath.Join(dir, "none")
	if err := Replay(none, 0, nil); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Replay of a missing folder: %v", err)
	}
	if _, err := Find(none, 1); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Find in a missing folder: %v", err)
	}
	if _, err := Verify(none, "", nil); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Verify of a missing folder: %v", err)
	}
}

// TestFindInOlderMonths: an empty file, as a crash may leave it, does not end the search.
func TestFindInOlderMonths(t *testing.T) {
	r := records(t, 3)
	dir := writeMonth(t, "2026-12.jsonl", line(t, r[0]), line(t, r[1]), line(t, r[2]))
	if err := os.WriteFile(filepath.Join(dir, "2027-01.jsonl"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if h, err := HashAt(dir, 2); err != nil || h != r[1].Hash {
		t.Errorf("HashAt = %s, %v", h, err)
	}
	for _, seq := range []int64{0, 4} {
		if _, err := Find(dir, seq); !errors.Is(err, ErrNotFound) {
			t.Errorf("Find(%d) = %v", seq, err)
		}
	}
}

func TestValuesOutsideTheFormat(t *testing.T) {
	for _, v := range []any{make(chan int), 0.5, map[string]any{"a": []any{1, 0.5}}, map[string]any{"ä": 1}, math.Inf(1)} {
		if b, err := Canonicalize(v); err == nil {
			t.Errorf("Canonicalize(%v) = %s", v, b)
		}
		if _, err := NewRecord(Event{Event: "x_y", Actor: ActorDaemon, Data: map[string]any{"v": v}}, 1, t0, ""); err == nil {
			t.Errorf("NewRecord accepted %v", v)
		}
	}
	for v, want := range map[any]string{7: "7", int64(maxSafeInt): "9007199254740991", int64(-maxSafeInt): "-9007199254740991"} {
		if b, err := EncodeJCS(v); err != nil || string(b) != want {
			t.Errorf("EncodeJCS(%v) = %s, %v", v, b, err)
		}
	}
	for _, v := range []any{int64(maxSafeInt + 1), int64(-maxSafeInt - 1), uint8(1), struct{}{}, json.Number("1e3")} {
		if b, err := EncodeJCS(v); !errors.Is(err, ErrNotCanonicalizable) {
			t.Errorf("EncodeJCS(%v) = %s, %v", v, b, err)
		}
	}
	for _, h := range []string{"ab", strings.Repeat("g", 64)} {
		if _, err := NewRecord(Event{Event: "x_y", Actor: ActorDaemon}, 2, t0, h); err == nil {
			t.Errorf("prev_hash %q accepted", h)
		}
	}
}

func TestDamagedAnchors(t *testing.T) {
	h := strings.Repeat("ab", 32)
	if a, err := ParseAnchor("7:" + strings.ToUpper(h)); err != nil || a != (Anchor{7, h}) {
		t.Errorf("%+v, %v", a, err)
	}
	for _, s := range []string{"", h, "7:ab", "0:" + h, "x:" + h, "7:" + h + "0"} {
		if a, err := ParseAnchor(s); err == nil {
			t.Errorf("ParseAnchor(%q) = %+v", s, a)
		}
	}
	good := "2026-12-03T06:00:00Z 7 " + h
	if as, err := ParseAnchorsFile(strings.NewReader("\ufeff# made by TidySafe\n\n" + good + "\n")); err != nil || len(as) != 1 || as[0].Seq != 7 {
		t.Errorf("%+v, %v", as, err)
	}
	for _, s := range []string{"7 " + h, good + " x", "2026-12-03T06:00:00Z x " + h} {
		if _, err := ParseAnchorsFile(strings.NewReader(good + "\n" + s + "\n")); err == nil || !strings.Contains(err.Error(), "line 2") {
			t.Errorf("%q: %v", s, err)
		}
	}
}

// TestOpenDamaged: a journal that is damaged before its last line is never opened, and never changed.
func TestOpenDamaged(t *testing.T) {
	requireUnix(t)
	r := records(t, 4)
	l := func(i int) string { return line(t, r[i]) }
	for name, lines := range map[string][]string{
		"one is missing":              {l(0), l(2), l(3)},
		"damaged before a torn end":   {l(0), "x\n", l(2)[:40]},
		"damaged before a broken end": {l(0), "x\n", "y\n"},
		"the first has a predecessor": {forged(t, r[0], func(m map[string]any) { m["prev_hash"] = r[3].Hash })},
	} {
		dir := writeMonth(t, "2026-12.jsonl", lines...)
		if _, _, err := Open(dir, clock.NewFake(t0)); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: %v", name, err)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "2026-12.jsonl")); string(b) != strings.Join(lines, "") {
			t.Errorf("%s: the file was changed", name)
		}
	}

	// The end is a whole line that is no record: cut and kept, like a torn one.
	dir := writeMonth(t, "2026-12.jsonl", l(0), l(1), "{\"half\":\n")
	j, rep, err := Open(dir, clock.NewFake(t0))
	if err != nil || rep == nil || rep.Bytes != 9 {
		t.Fatalf("broken last line: %+v, %v", rep, err)
	}
	if seq, _ := j.Tail(); seq != 3 {
		t.Errorf("tail %d, want 3 (journal_repaired)", seq)
	}
	j.Close()
	if b, _ := os.ReadFile(rep.SavedAs); string(b) != "{\"half\":\n" {
		t.Errorf("saved: %q", b)
	}

	// Nothing but a torn first line, and an empty file.
	for _, only := range []string{l(0)[:30], ""} {
		j, _, err := Open(writeMonth(t, "2026-12.jsonl", only), clock.NewFake(t0))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := j.Append(Event{Event: "x_y", Actor: ActorDaemon}); err != nil {
			t.Errorf("append after %q: %v", only, err)
		}
		if err := Replay(j.dir, 0, func(Record) error { return nil }); err != nil {
			t.Errorf("after %q: %v", only, err)
		}
		j.Close()
	}
}

// TestOpenChecksTheLastRecords: a break is found if it is among the last tailVerify records (§15.4).
func TestOpenChecksTheLastRecords(t *testing.T) {
	requireUnix(t)
	r := records(t, tailVerify+10)
	for _, c := range []struct {
		missing int
		found   bool
	}{{5, false}, {9, false}, {10, true}, {500, true}} {
		var lines []string
		for i := range r {
			if i != c.missing {
				lines = append(lines, line(t, r[i]))
			}
		}
		j, _, err := Open(writeMonth(t, "2026-12.jsonl", lines...), clock.NewFake(t0))
		if err == nil {
			j.Close()
		}
		if errors.Is(err, ErrCorrupt) != c.found {
			t.Errorf("record %d of %d is missing: %v", c.missing+1, len(r), err)
		}
	}
}

// TestDiskRefuses: the disk or its permissions refuse something. The journal says so and writes no more.
func TestDiskRefuses(t *testing.T) {
	requireUnix(t)
	if os.Getuid() == 0 {
		t.Skip("root may do everything")
	}
	r := records(t, 2)
	whole := []string{line(t, r[0]), line(t, r[1])}
	month := "2026-12.jsonl"
	lock := func(t *testing.T, p string, mode os.FileMode) {
		t.Helper()
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(p, 0o700) })
	}
	refused := func(t *testing.T, dir string) {
		t.Helper()
		if j, _, err := Open(dir, clock.NewFake(t0)); err == nil {
			j.Close()
			t.Error("opened")
		}
	}
	t.Run("the folder is a file", func(t *testing.T) { refused(t, filepath.Join(writeMonth(t, month, whole...), month)) })
	t.Run("the lock cannot be made", func(t *testing.T) {
		dir := writeMonth(t, month, whole...)
		lock(t, dir, 0o500)
		refused(t, dir)
	})
	t.Run("a month cannot be read", func(t *testing.T) {
		dir := writeMonth(t, month, whole...)
		lock(t, filepath.Join(dir, month), 0)
		refused(t, dir)
		if err := Replay(dir, 0, nil); !errors.Is(err, os.ErrPermission) {
			t.Errorf("Replay: %v", err)
		}
		if _, err := Find(dir, 1); !errors.Is(err, os.ErrPermission) {
			t.Errorf("Find: %v", err)
		}
	})
	for name, prepare := range map[string]func(t *testing.T, dir string){
		"the torn end cannot be cut": func(t *testing.T, dir string) { lock(t, filepath.Join(dir, month), 0o400) },
		"the torn end cannot be kept": func(t *testing.T, dir string) {
			os.Mkdir(filepath.Join(dir, "torn"), 0o700)
			lock(t, filepath.Join(dir, "torn"), 0o500)
		},
		"the folder for torn ends is a file": func(t *testing.T, dir string) { os.WriteFile(filepath.Join(dir, "torn"), nil, 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := writeMonth(t, month, whole[0], whole[1][:40])
			prepare(t, dir)
			refused(t, dir)
			if b, _ := os.ReadFile(filepath.Join(dir, month)); string(b) != whole[0]+whole[1][:40] {
				t.Error("the file was changed")
			}
		})
	}
	for name, breakIt := range map[string]func(t *testing.T, j *Journal){
		"the file is gone": func(t *testing.T, j *Journal) { j.f.Close() },
		"the next month cannot be made": func(t *testing.T, j *Journal) {
			j.clk.(*clock.Fake).Advance(31 * 24 * time.Hour)
			lock(t, j.dir, 0o500)
		},
	} {
		t.Run(name, func(t *testing.T) {
			clk := clock.NewFake(t0)
			j := openT(t, t.TempDir(), clk)
			appendN(t, j, clk, 1)
			seq, hash := j.Tail()
			breakIt(t, j)
			if _, err := j.Append(Event{Event: "x_y", Actor: ActorDaemon}); err == nil || errors.Is(err, ErrBroken) {
				t.Errorf("first append: %v", err)
			}
			if _, err := j.Append(Event{Event: "x_y", Actor: ActorDaemon}); !errors.Is(err, ErrBroken) {
				t.Errorf("second append: %v, want ErrBroken", err)
			}
			if s, h := j.Tail(); s != seq || h != hash {
				t.Errorf("the tail moved to %d", s)
			}
		})
	}
}
