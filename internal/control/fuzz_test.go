package control

import (
	"encoding/json"
	"testing"
)

// A request that is accepted is one JSON value with a known command and the arguments of its type.
func FuzzDecodeRequest(f *testing.F) {
	f.Add(`{"id":"1","cmd":"status"}`)
	f.Add(`{"id":"1","cmd":"undo","args":{"target":"12"}}`)
	f.Add(`{"id":"1","cmd":"status"}}`)
	f.Fuzz(func(t *testing.T, s string) {
		cmd, err := decodeRequest([]byte(s))
		if err != nil {
			return
		}
		spec, ok := commands[cmd.Name]
		if !ok || !idRE.MatchString(cmd.ID) || (spec.newArgs == nil) != (cmd.Args == nil) {
			t.Errorf("%q accepted as %+v", s, cmd)
		}
		if !json.Valid([]byte(s)) {
			t.Errorf("accepted, but no JSON: %q", s)
		}
	})
}
