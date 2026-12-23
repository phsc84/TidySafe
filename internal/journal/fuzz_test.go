package journal

import (
	"testing"
	"time"
)

// A line that is accepted is exactly the line the record would be written as.
func FuzzParseLine(f *testing.F) {
	r, err := NewRecord(Event{Event: "seen", Actor: ActorUser, ActorID: "pc:TEST-PC", Data: map[string]any{"to_seq": 3, "note": "ä"}}, 1, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), "")
	if err != nil {
		f.Fatal(err)
	}
	line, err := encodeLine(r)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(line[:len(line)-1])
	f.Add([]byte(`{"v":1}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		rec, err := parseLine(b)
		if err != nil {
			return
		}
		again, err := encodeLine(rec)
		if err != nil || string(again) != string(b)+"\n" {
			t.Errorf("%q becomes %q, %v", b, again, err)
		}
	})
}
